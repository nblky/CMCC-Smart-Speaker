// SPDX-License-Identifier: GPL-2.0-only
//! Local, single-request HTTP for the S1 development branch. Access is limited
//! by the private runtime directory. There is deliberately no network listener.
use crate::audio::{Backend, Command, mixer::EventLog};
use crate::{MODEL, VERSION};
use serde_json::{Value, json};
use std::fs::{self, File};
use std::io::{self, Read, Write};
use std::os::unix::fs::FileTypeExt;
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::Path;
use std::time::Duration;

const MAX_HEAD: usize = 2048;
const MAX_BODY: usize = 128;
type Failure = (&'static str, &'static str);
const BAD: Failure = ("400 Bad Request", "invalid_request");
const LARGE: Failure = ("413 Content Too Large", "request_too_large");

pub fn serve(dir: &Path, speaker: &impl Backend, events: Option<&EventLog>) -> io::Result<()> {
    let lock = File::open(dir)?;
    lock.try_lock()?;
    let path = dir.join("api.sock");
    // Only clean up a stale socket after claiming the single-instance lock.
    if fs::symlink_metadata(&path).is_ok_and(|m| m.file_type().is_socket()) {
        fs::remove_file(&path)?;
    }
    let listener = UnixListener::bind(&path)?;
    for stream in listener.incoming() {
        match stream {
            Ok(mut stream) => {
                let timeout = Some(Duration::from_secs(2));
                // An already disconnected client can reject socket options on macOS.
                // A single failed connection must never terminate the mixer owner.
                if stream.set_read_timeout(timeout).is_err()
                    || stream.set_write_timeout(timeout).is_err()
                {
                    continue;
                }
                let (status, body) = match handle(&mut stream, speaker, events) {
                    Ok(value) => ("200 OK", value),
                    Err((status, code)) => (status, json!({"error":code})),
                };
                let body = body.to_string();
                let _ = write!(
                    stream,
                    "HTTP/1.1 {status}\r\nContent-Type: application/json\r\nCache-Control: no-store\r\nConnection: close\r\nContent-Length: {}\r\n\r\n{body}",
                    body.len()
                );
            }
            Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
            Err(e) => return Err(e),
        }
    }
    Ok(())
}

pub(crate) fn handle(
    stream: &mut UnixStream,
    speaker: &impl Backend,
    events: Option<&EventLog>,
) -> Result<Value, Failure> {
    let mut buf = [0; MAX_HEAD];
    let mut used = 0;
    let mut headers = [httparse::EMPTY_HEADER; 16];
    let mut req = httparse::Request::new(&mut headers);
    let end = loop {
        if used == MAX_HEAD {
            return Err(LARGE);
        }
        let n = stream.read(&mut buf[used..]).map_err(|_| BAD)?;
        if n == 0 {
            return Err(BAD);
        }
        used += n;
        if let Some(i) = buf[..used].windows(4).position(|w| w == b"\r\n\r\n") {
            break i + 4;
        }
    };
    if !req.parse(&buf[..end]).map_err(|_| BAD)?.is_complete() {
        return Err(BAD);
    }
    let mut length = None;
    let mut is_json = false;
    for h in req.headers.iter() {
        if h.name.eq_ignore_ascii_case("transfer-encoding") {
            return Err(BAD);
        }
        if h.name.eq_ignore_ascii_case("content-length") {
            if length.is_some() || !h.value.iter().all(u8::is_ascii_digit) {
                return Err(BAD);
            }
            length = Some(
                std::str::from_utf8(h.value)
                    .map_err(|_| BAD)?
                    .parse::<usize>()
                    .map_err(|_| BAD)?,
            );
        }
        if h.name.eq_ignore_ascii_case("content-type") {
            is_json = h
                .value
                .split(|&b| b == b';')
                .next()
                .is_some_and(|v| v.eq_ignore_ascii_case(b"application/json"));
        }
    }
    let size = length.unwrap_or(0);
    if size > MAX_BODY {
        return Err(LARGE);
    }
    if used - end > size {
        return Err(BAD);
    }
    let mut body = [0; MAX_BODY];
    body[..used - end].copy_from_slice(&buf[end..used]);
    stream
        .read_exact(&mut body[used - end..size])
        .map_err(|_| BAD)?;
    let body = &body[..size];
    if req.method == Some("PUT") {
        if !is_json {
            return Err(("415 Unsupported Media Type", "expected_json"));
        }
        // Serde also accepts positional arrays for structs. Only expose named fields.
        if !body.trim_ascii_start().starts_with(b"{") {
            return Err(BAD);
        }
    }
    if req.method == Some("GET") && !body.is_empty() {
        return Err(BAD);
    }
    let cmd = match (req.method.unwrap_or_default(), req.path.unwrap_or_default()) {
        ("GET", "/api/v1/health") => {
            return Ok(
                json!({"service":"cmcc-sserverd","version":VERSION,"api_version":1,"model":MODEL}),
            );
        }
        ("GET", "/api/v1/device/capabilities") => {
            return Ok(json!({
                "model": MODEL, "api_version":1,
                "hardware":{"microphones":4,"led_count":12,"playback_rate_hz":48000,"capture_rate_hz":16000},
                "features":{"key_input": events.is_some_and(|log| log.key_input()),"volume":true,"media_mute":true,"microphone_mute":true,"mcp_stdio":cfg!(feature="mcp")}
            }));
        }
        ("GET", "/api/v1/device/runtime") => {
            return crate::runtime::snapshot(Path::new("/"))
                .ok_or(("503 Service Unavailable", "runtime_unavailable"));
        }
        ("GET", "/api/v1/audio") => Command::State,
        ("GET", "/api/v1/audio/events") => {
            return events
                .and_then(EventLog::snapshot)
                .ok_or(("503 Service Unavailable", "events_unavailable"));
        }
        ("PUT", "/api/v1/audio/volume") => {
            Command::Volume(serde_json::from_slice(body).map_err(|_| BAD)?)
        }
        ("PUT", "/api/v1/audio/mute") => {
            Command::Mute(serde_json::from_slice(body).map_err(|_| BAD)?)
        }
        ("PUT", "/api/v1/audio/microphone") => {
            Command::Microphone(serde_json::from_slice(body).map_err(|_| BAD)?)
        }
        (
            _,
            "/api/v1/health"
            | "/api/v1/device/capabilities"
            | "/api/v1/device/runtime"
            | "/api/v1/audio"
            | "/api/v1/audio/events"
            | "/api/v1/audio/volume"
            | "/api/v1/audio/mute"
            | "/api/v1/audio/microphone",
        ) => return Err(("405 Method Not Allowed", "method_not_allowed")),
        _ => return Err(("404 Not Found", "unknown_route")),
    };
    match speaker.request(cmd) {
        Ok(state) => Ok(json!(state)),
        Err(e) if e.kind() == io::ErrorKind::InvalidInput => Err(BAD),
        Err(_) => Err(("503 Service Unavailable", "audio_unavailable")),
    }
}
