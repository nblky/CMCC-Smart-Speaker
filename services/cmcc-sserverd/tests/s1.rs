// SPDX-License-Identifier: GPL-2.0-only
use serde_json::{Value, json};
use std::fs;
use std::io::{Read, Write};
use std::os::unix::fs::DirBuilderExt;
use std::os::unix::net::{UnixDatagram, UnixStream};
use std::path::PathBuf;
#[cfg(feature = "mcp")]
use std::process::Stdio;
use std::process::{Child, Command};
use std::sync::atomic::{AtomicUsize, Ordering};
use std::thread;
use std::time::{Duration, Instant};

const STATE: &str = r#"{"level":25,"percent":25,"step":3,"mediaMuted":false,"micMuted":true}"#;
const MUTED: &str = r#"{"level":0,"percent":25,"step":3,"mediaMuted":true,"micMuted":true}"#;
static ID: AtomicUsize = AtomicUsize::new(0);

struct S1 {
    dir: PathBuf,
    child: Option<Child>,
}

impl Drop for S1 {
    fn drop(&mut self) {
        if let Some(child) = &mut self.child {
            let _ = child.kill();
            let _ = child.wait();
        }
        let _ = fs::remove_dir_all(&self.dir);
    }
}

impl S1 {
    fn new() -> Self {
        // macOS TMPDIR paths may exceed the Unix socket name limit.
        let dir = PathBuf::from(format!(
            "/tmp/s1-{}-{}",
            std::process::id(),
            ID.fetch_add(1, Ordering::Relaxed)
        ));
        fs::DirBuilder::new().mode(0o700).create(&dir).unwrap();
        Self { dir, child: None }
    }
    fn command(&self) -> Command {
        let mut c = Command::new(env!("CARGO_BIN_EXE_cmcc-sserverd"));
        c.env("CMCC_MODEL", "CMCC-S1")
            .env("CMCC_SSERVERD_RUN_DIR", &self.dir)
            .env("CMCC_S1_AUDIO_SOCKET", self.dir.join("audio"));
        c
    }
    fn start(&mut self) {
        // First execution on a busy build host can take longer than a warm start.
        // This deadline covers test setup only, never a device operation.
        let deadline = Instant::now() + Duration::from_secs(10);
        let child = self.child.insert(self.command().spawn().unwrap());
        let path = self.dir.join("api.sock");
        loop {
            if let Some(status) = child.try_wait().unwrap() {
                panic!(
                    "server exited before listening on {}: {status}",
                    path.display()
                );
            }
            // bind() publishes the pathname before listen() can accept requests.
            let Err(error) = UnixStream::connect(&path) else {
                return;
            };
            assert!(
                Instant::now() < deadline,
                "waiting for {}: {error}",
                path.display()
            );
            thread::sleep(Duration::from_millis(10));
        }
    }
    fn mock(&self, replies: Vec<(&'static str, &'static str)>) -> thread::JoinHandle<()> {
        let socket = UnixDatagram::bind(self.dir.join("audio")).unwrap();
        socket
            .set_read_timeout(Some(Duration::from_secs(5)))
            .unwrap();
        thread::spawn(move || {
            for (command, reply) in replies {
                let mut buf = [0u8; 128];
                let (n, from) = socket.recv_from(&mut buf).unwrap();
                assert_eq!(&buf[..n], command.as_bytes());
                socket
                    .send_to(reply.as_bytes(), from.as_pathname().unwrap())
                    .unwrap();
            }
        })
    }
    fn raw(&self, request: &str, status: u16) -> Value {
        let mut s = UnixStream::connect(self.dir.join("api.sock")).unwrap();
        s.set_read_timeout(Some(Duration::from_secs(5))).unwrap();
        s.write_all(request.as_bytes()).unwrap();
        let mut response = String::new();
        s.read_to_string(&mut response).unwrap();
        assert!(
            response.starts_with(&format!("HTTP/1.1 {status} ")),
            "{response}"
        );
        serde_json::from_str(response.split_once("\r\n\r\n").unwrap().1).unwrap()
    }
    fn get(&self, path: &str, status: u16) -> Value {
        self.raw(
            &format!("GET /api/v1/{path} HTTP/1.1\r\nHost: localhost\r\n\r\n"),
            status,
        )
    }
    fn put(&self, control: &str, body: &str, status: u16) -> Value {
        self.raw(&format!("PUT /api/v1/audio/{control} HTTP/1.1\r\nContent-Type: application/json\r\nContent-Length: {}\r\n\r\n{body}",body.len()),status)
    }
}

#[test]
fn s1_only_and_single_instance() {
    let mut s = S1::new();
    for m in ["", "CMCC-SL1", "CMCC-MINI S1I"] {
        assert!(
            !s.command()
                .env("CMCC_MODEL", m)
                .output()
                .unwrap()
                .status
                .success()
        );
    }
    s.start();
    assert!(!s.command().output().unwrap().status.success());
    assert_eq!(s.get("health", 200)["model"], "CMCC-S1");
    let caps = s.get("device/capabilities", 200);
    assert_eq!(
        caps["hardware"],
        json!({"microphones":4,"playback_rate_hz":48000,"capture_rate_hz":16000,"led_count":12})
    );
    assert_eq!(caps["features"]["mcp_stdio"], cfg!(feature = "mcp"));
    s.get("audio", 503);
    s.raw("POST /api/v1/device/runtime HTTP/1.1\r\n\r\n", 405);
    s.get("device/runtime?pid=1", 404);
    s.get("audio/events?limit=1", 404);
    s.put("events", "{}", 405);
    s.get("unknown", 404);
}

#[test]
fn go_socket_contract_and_recovery() {
    let mut s = S1::new();
    s.start();
    let mock = s.mock(vec![
        ("state", r#"{"error":"not ready"}"#),
        ("state", "not json"),
        ("state", STATE),
        ("volume-percent 0", MUTED),
        ("media-mute 0", STATE),
        ("media-mute 1", MUTED),
        ("volume-percent 25", STATE),
    ]);
    s.get("audio", 503);
    s.get("audio", 503);
    assert_eq!(s.get("audio", 200)["micMuted"], true);
    let muted = s.put("volume", r#"{"percent":0}"#, 200);
    assert_eq!(muted["level"], 0);
    assert_eq!(muted["percent"], 25);
    assert_eq!(s.put("mute", r#"{"muted":false}"#, 200)["level"], 25);
    assert_eq!(s.put("mute", r#"{"muted":true}"#, 200)["mediaMuted"], true);
    assert_eq!(s.put("volume", r#"{"percent":25}"#, 200)["level"], 25);
    mock.join().unwrap();
    assert!(fs::read_dir(&s.dir).unwrap().all(|p| {
        !p.unwrap()
            .file_name()
            .to_string_lossy()
            .starts_with("reply-")
    }));
}

#[test]
fn microphone_requires_consistent_acknowledgement() {
    let mut s = S1::new();
    s.start();
    const PENDING: &str =
        r#"{"level":0,"percent":25,"step":3,"mediaMuted":true,"micMuted":true,"micPending":true}"#;
    const OPEN: &str = r#"{"level":0,"percent":25,"step":3,"mediaMuted":true,"micMuted":false}"#;
    let mock = s.mock(vec![
        ("mic 1", PENDING), ("state", PENDING), ("mic 1", MUTED),
        ("mic 0", MUTED), ("mic 0", OPEN),
        ("state", r#"{"level":0,"percent":25,"step":3,"mediaMuted":true,"micMuted":false,"micPending":true}"#),
        ("state", r#"{"level":0,"percent":25,"step":3,"mediaMuted":false,"micMuted":false}"#),
        ("state", r#"{"level":25,"percent":25,"step":1,"mediaMuted":false,"micMuted":false}"#),
    ]);
    s.put("microphone", r#"{"muted":true}"#, 503);
    assert_eq!(s.get("audio", 200)["micPending"], true);
    assert_eq!(
        s.put("microphone", r#"{"muted":true}"#, 200)["micMuted"],
        true
    );
    s.put("microphone", r#"{"muted":false}"#, 503);
    assert_eq!(
        s.put("microphone", r#"{"muted":false}"#, 200),
        serde_json::from_str::<Value>(OPEN).unwrap()
    );
    for _ in 0..3 {
        s.get("audio", 503);
    }
    mock.join().unwrap();
}

#[test]
fn rejects_bad_requests_before_contacting_audio() {
    let mut s = S1::new();
    s.start();
    s.get("audio/volume", 405);
    for body in [
        r#"{"percent":101}"#,
        r#"{"percent":-1}"#,
        r#"{"percent":3.5}"#,
        r#"{"percent":12,"mic":1}"#,
        r#"{"percent":1,"percent":2}"#,
        "[25]",
        "{}",
    ] {
        s.put("volume", body, 400);
    }
    s.put("mute", r#"{"muted":1}"#, 400);
    s.put("mute", "[true]", 400);
    s.get("audio/microphone", 405);
    for body in [
        "[false]",
        "{}",
        r#"{"muted":0}"#,
        r#"{"muted":true,"muted":false}"#,
        r#"{"muted":false,"percent":20}"#,
    ] {
        s.put("microphone", body, 400);
    }
    for (headers, status) in [
        ("Content-Length: 129", 413),
        ("Content-Length: 0\r\nContent-Length: 0", 400),
        ("Transfer-Encoding: chunked", 400),
        ("Content-Length: 0", 415),
    ] {
        s.raw(
            &format!("PUT /api/v1/audio/mute HTTP/1.1\r\n{headers}\r\n\r\n"),
            status,
        );
    }
    assert_eq!(s.get("health", 200)["api_version"], 1);
}

#[cfg(feature = "mcp")]
#[test]
fn mcp_lifecycle_and_audio() {
    let s = S1::new();
    let mock = s.mock(vec![("state", STATE), ("volume-percent 25", STATE)]);
    let mut p = s
        .command()
        .arg("--mcp-stdio")
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .spawn()
        .unwrap();
    let mut stdin = p.stdin.take().unwrap();
    for request in [
        json!({"jsonrpc":"2.0","id":1,"method":"tools/list"}),
        json!({"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"test","version":"1"},"capabilities":{}}}),
        json!({"jsonrpc":"2.0","method":"notifications/initialized"}),
        json!({"jsonrpc":"2.0","id":3,"method":"tools/list"}),
        json!({"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"speaker_get_audio"}}),
        json!({"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"speaker_set_volume","arguments":{"percent":101}}}),
        json!({"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"speaker_set_volume","arguments":[25]}}),
        json!({"jsonrpc":"2.0","id":"ok","method":"tools/call","params":{"name":"speaker_set_volume","arguments":{"percent":25}}}),
    ] {
        writeln!(stdin, "{request}").unwrap();
    }
    drop(stdin);
    let out = p.wait_with_output().unwrap();
    assert!(out.status.success());
    let replies: Vec<Value> = String::from_utf8(out.stdout)
        .unwrap()
        .lines()
        .map(|s| serde_json::from_str(s).unwrap())
        .collect();
    assert_eq!(replies.len(), 7);
    assert_eq!(replies[0]["error"]["code"], -32002);
    assert_eq!(replies[1]["result"]["protocolVersion"], "2025-11-25");
    assert_eq!(replies[2]["result"]["tools"].as_array().unwrap().len(), 2);
    assert_eq!(replies[3]["result"]["content"][0]["type"], "text");
    assert_eq!(replies[4]["error"]["code"], -32602);
    assert_eq!(replies[5]["error"]["code"], -32602);
    assert_eq!(replies[6]["id"], "ok");
    let text = replies[6]["result"]["content"][0]["text"].as_str().unwrap();
    assert_eq!(serde_json::from_str::<Value>(text).unwrap()["level"], 25);
    mock.join().unwrap();
}

// Keep the documentation executable without adding a parser to the device.
#[test]
fn openapi_examples_match_local_service() {
    let spec: Value =
        serde_json::from_str(include_str!("../../../docs/s1-rust/openapi.json")).unwrap();
    let paths = spec["paths"].as_object().unwrap();
    let mut s = S1::new();
    s.start();
    let mock = s.mock(vec![
        ("state", STATE_40),
        ("volume-percent 40", STATE_40),
        ("media-mute 1", MUTED_40),
        (
            "mic 1",
            r#"{"level":0,"percent":40,"step":5,"mediaMuted":true,"micMuted":true}"#,
        ),
    ]);
    const STATE_40: &str =
        r#"{"level":40,"percent":40,"step":5,"mediaMuted":false,"micMuted":false}"#;
    const MUTED_40: &str =
        r#"{"level":0,"percent":40,"step":5,"mediaMuted":true,"micMuted":false}"#;
    let routes = [
        "health",
        "device/capabilities",
        "device/runtime",
        "audio",
        "audio/events",
        "audio/volume",
        "audio/mute",
        "audio/microphone",
    ];
    assert_eq!(paths.len(), routes.len());
    for path in routes {
        let ops = &paths[&format!("/api/v1/{path}")];
        assert_eq!(ops.as_object().unwrap().len(), 1);
        if matches!(path, "device/runtime" | "audio/events") {
            // No S1 release file or running mixer in this host process.
            let error = if path == "audio/events" {
                "events_unavailable"
            } else {
                "runtime_unavailable"
            };
            assert_eq!(
                s.get(path, 503),
                spec["components"]["responses"][error]["content"]["application/json"]["example"]
            );
            continue;
        }
        let (op, got) = if let Some(control) = path.strip_prefix("audio/") {
            let op = &ops["put"];
            let sample = &op["requestBody"]["content"]["application/json"]["example"];
            (op, s.put(control, &sample.to_string(), 200))
        } else {
            (&ops["get"], s.get(path, 200))
        };
        let mut expected = op["responses"]["200"]["content"]["application/json"]["example"].clone();
        if path == "device/capabilities" && cfg!(feature = "mcp") {
            expected["features"]["mcp_stdio"] = json!(true);
        }
        assert_eq!(got, expected, "{path}");
    }
    mock.join().unwrap();
    for (name, got) in [
        (
            "invalid_request",
            s.put("volume", r#"{"percent":101}"#, 400),
        ),
        ("unknown_route", s.get("missing", 404)),
        ("method_not_allowed", s.get("audio/mute", 405)),
        ("request_too_large", s.put("volume", &"x".repeat(129), 413)),
        (
            "expected_json",
            s.raw(
                "PUT /api/v1/audio/mute HTTP/1.1\r\nContent-Length: 0\r\n\r\n",
                415,
            ),
        ),
        ("audio_unavailable", s.get("audio", 503)),
    ] {
        assert_eq!(
            got,
            spec["components"]["responses"][name]["content"]["application/json"]["example"]
        );
    }
}
