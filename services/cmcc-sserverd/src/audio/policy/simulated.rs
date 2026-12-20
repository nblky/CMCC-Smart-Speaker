// SPDX-License-Identifier: GPL-2.0-only
//! Exercise the HTTP handler against the candidate Rust policy, without a running daemon.
use super::history::{Event, History, Source, dispatch};
use super::{Command, State, io, restore};
use crate::audio::Backend;
use std::cell::{Cell, RefCell};
use std::io::Write;
use std::os::unix::net::UnixStream;
use std::time::Duration;

struct Simulated {
    state: Cell<State>,
    history: RefCell<History>,
    online: Cell<bool>,
    fail_write: Cell<bool>,
    writes: Cell<usize>,
    revision: Cell<u64>,
    notified: Cell<Option<u64>>,
    subscribed: Cell<bool>,
}

impl Simulated {
    fn boot(saved: Option<State>) -> Self {
        Self {
            state: Cell::new(restore(saved, 0)),
            history: RefCell::default(),
            online: Cell::new(true),
            fail_write: Cell::new(false),
            writes: Cell::new(0),
            revision: Cell::new(0),
            notified: Cell::new(None),
            subscribed: Cell::new(true),
        }
    }

    fn put(&self, level: u8) -> Result<serde_json::Value, (&'static str, &'static str)> {
        let (mut client, mut server) = UnixStream::pair().unwrap();
        let body = format!(r#"{{"percent":{level}}}"#);
        write!(client, "PUT /api/v1/audio/volume HTTP/1.1\r\nHost: localhost\r\nContent-Type: application/json\r\nContent-Length: {}\r\n\r\n{body}", body.len()).unwrap();
        client.shutdown(std::net::Shutdown::Write).unwrap();
        crate::http::handle(&mut server, self, None)
    }

    fn request_at(&self, command: Command, expected_revision: Option<u64>) -> io::Result<State> {
        if !self.online.get() {
            return Err(io::ErrorKind::NotConnected.into());
        }
        if expected_revision.is_some_and(|revision| revision != self.revision.get()) {
            return Err(io::ErrorKind::WouldBlock.into());
        }
        let mut state = self.state.get();
        let changed = dispatch(
            &mut state,
            &mut self.history.borrow_mut(),
            Duration::ZERO,
            Event::Control(Source::Http, command),
            |_| {
                self.writes.set(self.writes.get() + 1);
                if self.fail_write.get() {
                    return Err(io::ErrorKind::TimedOut.into());
                }
                Ok(())
            },
        )?;
        if changed {
            self.state.set(state);
            self.revision.set(self.revision.get() + 1);
            if self.subscribed.get() {
                self.notified.set(Some(self.revision.get()));
            }
        }
        Ok(state)
    }
}

impl Backend for Simulated {
    fn request(&self, command: Command) -> io::Result<State> {
        self.request_at(command, None)
    }
}

#[test]
fn http_recovery_and_lost_notifications_do_not_repeat_writes() {
    let board = Simulated::boot(None);
    let unavailable = Err(("503 Service Unavailable", "audio_unavailable"));
    board.online.set(false);
    assert!(board.request(Command::State).is_err());
    assert_eq!(board.put(40), unavailable);
    assert_eq!(board.writes.get(), 0);
    board.online.set(true);
    board.fail_write.set(true);
    assert_eq!(board.put(40), unavailable);
    assert_eq!(board.request(Command::State).unwrap().level, 33);
    assert_eq!(board.revision.get(), 0);
    assert_eq!(board.notified.get(), None);
    board.fail_write.set(false);
    board.subscribed.set(false);
    assert_eq!(board.put(40).unwrap()["level"], 40);
    assert_eq!(board.revision.get(), 1);
    assert_eq!(board.notified.get(), None);
    let stale = Command::Volume(super::Volume { percent: 100 });
    assert_eq!(
        board.request_at(stale, Some(0)).unwrap_err().kind(),
        io::ErrorKind::WouldBlock
    );
    board.subscribed.set(true);
    let snapshot = board.request(Command::State).unwrap();
    assert_eq!(snapshot.level, 40);
    assert_eq!(board.put(40).unwrap()["level"], 40);
    assert_eq!(board.writes.get(), 2); // one failed attempt and one success
    assert_eq!(board.revision.get(), 1);
    let restarted = Simulated::boot(Some(snapshot));
    assert_eq!(restarted.request(Command::State).unwrap(), snapshot);
    assert_eq!(restarted.writes.get(), 0);
    assert_eq!(restarted.put(41).unwrap()["level"], 41);
    assert_eq!(restarted.writes.get(), 1);
    assert_eq!(restarted.notified.get(), Some(1));
}
