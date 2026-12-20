// SPDX-License-Identifier: GPL-2.0-only
//! CMCC-S1 migration adapter. cmcc-web serializes saved volume and key/receiver
//! synchronization. In Speaker OS it delegates the hardware commit to the Rust mixer worker.
use super::{Backend, Command, Mute, State, Volume};
use std::cell::Cell;
use std::io;
use std::os::unix::net::UnixDatagram;
use std::path::Path;
use std::time::Duration;

pub struct GoAudio<'a> {
    dir: &'a Path,
    backend: &'a Path,
    sequence: Cell<u64>,
}

impl<'a> GoAudio<'a> {
    pub fn new(dir: &'a Path, backend: &'a Path) -> Self {
        Self {
            dir,
            backend,
            sequence: Cell::new(0),
        }
    }

    fn exchange(&self, socket: UnixDatagram, message: &[u8]) -> io::Result<State> {
        let timeout = Some(Duration::from_secs(3));
        socket.set_read_timeout(timeout)?;
        socket.set_write_timeout(timeout)?;
        socket.connect(self.backend)?;
        socket.send(message)?;
        let mut buf = [0; 513];
        let n = socket.recv(&mut buf)?;
        if n > 512 {
            return Err(io::ErrorKind::InvalidData.into());
        }
        let state: State = serde_json::from_slice(&buf[..n])?;
        if !(1..=100).contains(&state.percent)
            || state.step != super::policy::step(state.percent)
            || state.level != if state.media_muted { 0 } else { state.percent }
            || state.mic_pending && !state.mic_muted
        {
            return Err(io::ErrorKind::InvalidData.into());
        }
        Ok(state)
    }
}

impl Backend for GoAudio<'_> {
    fn request(&self, command: Command) -> io::Result<State> {
        let message = match &command {
            Command::State => "state".to_owned(),
            Command::Volume(Volume { percent }) if *percent <= 100 => {
                format!("volume-percent {percent}")
            }
            Command::Volume(_) => return Err(io::ErrorKind::InvalidInput.into()),
            Command::Mute(Mute { muted }) => format!("media-mute {}", u8::from(*muted)),
            Command::Microphone(Mute { muted }) => format!("mic {}", u8::from(*muted)),
        };
        // A delayed reply after a timeout must not satisfy a subsequent command.
        let seq = self.sequence.get();
        self.sequence.set(seq.wrapping_add(1));
        let path = self.dir.join(format!("reply-{}-{seq}", std::process::id()));
        let socket = UnixDatagram::bind(&path)?;
        let result = self.exchange(socket, message.as_bytes());
        let _ = std::fs::remove_file(path);
        let state = result?;
        if let Command::Microphone(Mute { muted }) = command
            && (state.mic_muted != muted || state.mic_pending)
        {
            return Err(io::ErrorKind::InvalidData.into());
        }
        Ok(state)
    }
}
