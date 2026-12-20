// SPDX-License-Identifier: GPL-2.0-only
//! Single S1 ALSA writer. Only cmcc-web's serialized state transitions use this private socket.
use super::policy::History;
use std::fs::{self, File};
use std::io::{self, Read, Write};
use std::os::unix::fs::{FileTypeExt, OpenOptionsExt};
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::Path;
use std::sync::{Arc, Mutex};
use std::time::Duration;

#[cfg(any(
    test,
    all(
        target_os = "linux",
        target_arch = "aarch64",
        target_pointer_width = "64"
    )
))]
mod alsa;

#[derive(Clone, Copy, Debug)]
enum Control {
    Media,
    Mic,
}

const OWNER: &str = "/run/cmcc-s1-mixer.lock";

// The HTTP thread can only copy the ring. Do not hold the lock while
// formatting JSON, waiting on the browser or reading a command frame.
#[derive(Default)]
pub struct EventLog(Arc<Mutex<History>>, Arc<std::sync::atomic::AtomicBool>);

impl EventLog {
    pub fn key_input(&self) -> bool {
        self.1.load(std::sync::atomic::Ordering::Relaxed)
    }

    pub fn snapshot(&self) -> Option<serde_json::Value> {
        let history = self.0.try_lock().ok()?.clone();
        Some(history.snapshot())
    }
}

fn control(request: [u8; 2]) -> io::Result<(Control, u8)> {
    match request {
        [b'M', muted @ 0..=1] => Ok((Control::Mic, 1 - muted)),
        _ => Err(io::ErrorKind::InvalidInput.into()),
    }
}

fn write_control(control: Control, value: u8, client: &UnixStream) -> io::Result<()> {
    #[cfg(all(
        target_os = "linux",
        target_arch = "aarch64",
        target_pointer_width = "64"
    ))]
    {
        alsa::apply(control, value, client)
    }
    #[cfg(not(all(
        target_os = "linux",
        target_arch = "aarch64",
        target_pointer_width = "64"
    )))]
    {
        let _ = (control, value, client);
        Err(io::ErrorKind::Unsupported.into())
    }
}

fn transaction(
    mut stream: UnixStream,
    history: &Mutex<History>,
    apply: impl FnOnce(Control, u8, &UnixStream) -> io::Result<()>,
) -> io::Result<()> {
    stream.set_read_timeout(Some(Duration::from_millis(300)))?;
    stream.set_write_timeout(Some(Duration::from_millis(300)))?;
    let mut request = [0; 10];
    stream.read_exact(&mut request[..2])?;
    let len = match request[0] {
        b'B' => 5,
        b'P' => 10,
        _ => 2,
    };
    stream.read_exact(&mut request[2..len])?;
    // No concatenated requests. A partial frame must never reach the mixer.
    if stream.read(&mut [0])? != 0 {
        return Err(io::ErrorKind::InvalidInput.into());
    }
    let frame = &request[..len];
    let result = match *frame {
        [b'H', 1] => {
            let snapshot = history.lock().unwrap().clone();
            return snapshot.report(&mut stream);
        }
        [b'F', phase] => history.lock().unwrap().phase(phase),
        [op, value] => control([op, value]).and_then(|(ctl, gain)| apply(ctl, gain, &stream)),
        _ => {
            let reply = history
                .lock()
                .unwrap()
                .media(frame, |gain| apply(Control::Media, gain, &stream));
            match reply {
                Ok(response) => return stream.write_all(&response),
                Err(error) => Err(error),
            }
        }
    };
    stream.write_all(if result.is_ok() { b"+" } else { b"-" })
}

pub fn start(dir: &Path) -> io::Result<EventLog> {
    let lock = File::options()
        .read(true)
        .write(true)
        .create(true)
        .truncate(false)
        .mode(0o600)
        .open(OWNER)?;
    lock.try_lock()?;
    let path = dir.join("mixer.sock");
    if fs::symlink_metadata(&path).is_ok_and(|m| m.file_type().is_socket()) {
        fs::remove_file(&path)?;
    }
    let listener = UnixListener::bind(path)?;
    let events = EventLog::default();
    let history = Arc::clone(&events.0);
    #[cfg(all(target_os = "linux", target_arch = "aarch64"))]
    let input_ready = Arc::clone(&events.1);
    std::thread::Builder::new()
        .name("s1-mixer".into())
        .stack_size(128 * 1024)
        .spawn(move || {
            let _owner = lock;
            #[cfg(all(target_os = "linux", target_arch = "aarch64"))]
            let mut keys = super::policy::Keys::open();
            #[cfg(all(target_os = "linux", target_arch = "aarch64"))]
            input_ready.store(keys.connected(), std::sync::atomic::Ordering::Relaxed);
            loop {
                #[cfg(all(target_os = "linux", target_arch = "aarch64"))]
                {
                    let was_connected = keys.connected();
                    let result = keys.ready(&listener);
                    if keys.connected() != was_connected {
                        input_ready.store(keys.connected(), std::sync::atomic::Ordering::Relaxed);
                    }
                    match result {
                        Ok(true) => (),
                        Ok(false) => continue,
                        Err(error) => {
                            eprintln!("S1 mixer poll failed: {error}");
                            std::process::exit(1);
                        }
                    }
                }
                match listener.accept().map(|(client, _)| client) {
                    Ok(stream) => {
                        let _ = transaction(stream, &history, write_control);
                    }
                    Err(err) if err.kind() == io::ErrorKind::Interrupted => continue,
                    Err(_) => std::process::exit(1),
                }
            }
        })?;
    Ok(events)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::net::Shutdown;

    #[test]
    fn history_read_is_nonblocking_and_does_not_consume_events() {
        let log = EventLog::default();
        assert_eq!(
            log.snapshot(),
            Some(serde_json::json!({"events":[],"truncated":false}))
        );
        let mut writer = log.0.lock().unwrap();
        writer.phase(4).unwrap();
        assert!(log.snapshot().is_none());
        drop(writer);
        let first = log.snapshot().unwrap();
        assert_eq!(first["events"][0]["phase"], "speaking");
        assert_eq!(log.snapshot().unwrap(), first);
    }

    #[test]
    fn allow_only_absolute_mixer_inputs() {
        assert!(control([b'V', 33]).is_err());
        assert_eq!(control([b'M', 1]).unwrap().1, 0);
        assert_eq!(control([b'M', 0]).unwrap().1, 1);
        for bad in [[b'V', 101], [b'M', 2], [b'+', 1]] {
            assert!(control(bad).is_err());
        }
    }

    #[test]
    fn one_frame_one_write_and_no_retry() {
        for (frame, expected) in [(&b"M\x01"[..], true), (b"M", false), (b"M\x01M\x00", false)] {
            let (mut client, server) = UnixStream::pair().unwrap();
            client.write_all(frame).unwrap();
            client.shutdown(Shutdown::Write).unwrap();
            let mut called = false;
            let result = transaction(server, &Mutex::default(), |ctl, gain, _| {
                assert!(matches!(ctl, Control::Mic));
                assert_eq!(gain, 0);
                called = true;
                Err(io::ErrorKind::TimedOut.into())
            });
            assert_eq!(result.is_ok(), expected);
            assert_eq!(called, expected);
            if expected {
                let mut reply = [0];
                client.read_exact(&mut reply).unwrap();
                assert_eq!(&reply, b"-");
            }
        }
    }
    #[test]
    fn malformed_frames_and_observers_have_no_writer() {
        let history = Mutex::default();
        let media = [b'P', 40, 0, 2, b'V', 90, 0, 0, 0, 0];
        let boot = [b'B', 33, 4, 0, 0];
        let send = |frame: &[u8]| {
            let (mut client, server) = UnixStream::pair().unwrap();
            client.write_all(frame).unwrap();
            client.shutdown(Shutdown::Write).unwrap();
            let result = transaction(server, &history, |_, _, _| {
                panic!("observer or malformed request wrote to ALSA")
            });
            let mut reply = Vec::new();
            if result.is_ok() {
                client.read_to_end(&mut reply).unwrap();
            }
            reply
        };
        for frame in [media.as_slice(), boot.as_slice()] {
            for len in 0..frame.len() {
                assert!(send(&frame[..len]).is_empty());
            }
            assert!(send(&[frame, &media].concat()).is_empty());
        }
        for frame in [
            b"V\x63".as_slice(),
            b"?\x01",
            b"F\x06",
            b"H\x02",
            b"B\x21\x04\x00\x65",
            b"P\x00\x00\x02V\x5a\0\0\0\0",
        ] {
            assert_eq!(send(frame), b"-");
        }
        assert_eq!(send(b"H\x01"), b"+\x00");
        for phase in 0..=5 {
            assert_eq!(send(&[b'F', phase]), b"+");
        }
        let report = send(b"H\x01");
        assert_eq!(report.len(), 2 + 6 * 16);
        assert_eq!(report[..2], [b'+', 6]);
        for (i, row) in report[2..].chunks_exact(16).enumerate() {
            assert_eq!(row[12..], [128 + i as u8, 0, 0, 0]);
        }
    }
}
