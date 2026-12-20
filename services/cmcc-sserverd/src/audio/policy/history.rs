// SPDX-License-Identifier: GPL-2.0-only
//! Bounded S1 history. No strings, peer names, raw voice or request payloads.
use super::contacts::Contact;
use super::{Command, Input, State, apply};
use serde_json::{Value, json};
use std::io;
use std::time::Duration;

pub(super) const CAPACITY: usize = 32;
const PHASES: [&str; 6] = [
    "offline",
    "idle",
    "listening",
    "thinking",
    "speaking",
    "error",
];

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
#[repr(u8)]
pub(super) enum Source {
    Http = 1,
    Gateway = 2,
    TrVolume = 3,
    Socket = 4,
    Airplay = 5,
    Bluetooth = 6,
    EspHome = 7,
    Sendspin = 8,
    LocalVoice = 9,
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum Origin {
    Control(Source),
    Key(Contact),
    Voice(u8),
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) struct Record {
    pub at: Duration,
    pub origin: Origin,
    pub before: u8,
    pub after: u8,
    pub result: Result<bool, io::ErrorKind>,
}

#[derive(Clone, Default)]
pub(in crate::audio) struct History {
    records: [Option<Record>; CAPACITY],
    next: usize,
    pub overwritten: u64,
}

impl History {
    // Serialise only the bounded, fixed-label view used by the Web client.
    // Keep the insertion order even when NTP corrects the wall clock.
    pub(in crate::audio) fn snapshot(&self) -> Value {
        let events: Vec<_> = self
            .entries()
            .map(|entry| {
                let at = entry.at.as_millis() as u64;
                let source = match entry.origin {
                    Origin::Voice(id) => return json!({"atMs":at, "phase":PHASES[id as usize]}),
                    Origin::Key(key) if key.code == 115 => "key-115",
                    Origin::Key(_) => "key-114",
                    Origin::Control(Source::Http) => "web",
                    Origin::Control(Source::Gateway) => "sserverd",
                    Origin::Control(Source::TrVolume) => "tr-volume",
                    Origin::Control(Source::Socket) => "socket",
                    Origin::Control(Source::Airplay) => "airplay",
                    Origin::Control(Source::Bluetooth) => "bluetooth",
                    Origin::Control(Source::EspHome) => "esphome",
                    Origin::Control(Source::Sendspin) => "sendspin",
                    Origin::Control(Source::LocalVoice) => "local-voice",
                };
                let mut event = json!({"atMs":at, "source":source, "before":entry.before,
                                   "after":entry.after, "failed":entry.result.is_err()});
                if let Origin::Key(key) = entry.origin {
                    event["heldMs"] = json!(key.held.as_millis() as u32);
                }
                event
            })
            .collect();
        let mut result = json!({"truncated":self.overwritten > 0});
        result["events"] = Value::Array(events);
        result
    }

    pub(super) fn entries(&self) -> impl Iterator<Item = &Record> {
        let (head, tail) = self.records.split_at(self.next);
        tail.iter().chain(head).flatten()
    }

    // The observer can append a phase but cannot access the mixer or media state.
    pub(super) fn record_phase(&mut self, at: Duration, phase: u8) -> io::Result<()> {
        if usize::from(phase) >= PHASES.len() {
            return Err(io::ErrorKind::InvalidInput.into());
        }
        self.push(Record {
            at,
            origin: Origin::Voice(phase),
            before: 0,
            after: 0,
            result: Ok(false),
        });
        Ok(())
    }

    fn push(&mut self, record: Record) {
        if self.records[self.next].replace(record).is_some() {
            self.overwritten = self.overwritten.saturating_add(1);
        }
        self.next = (self.next + 1) % CAPACITY;
    }
}

pub(super) enum Event {
    Control(Source, Command),
    Key(Contact),
    LocalStep(bool),
}

/// Process an already classified event. Voice transitions cannot supply a media command.
pub(super) fn dispatch(
    state: &mut State,
    history: &mut History,
    at: Duration,
    event: Event,
    write: impl FnOnce(u8) -> io::Result<()>,
) -> io::Result<bool> {
    let before = state.level;
    let (origin, input) = match event {
        Event::Control(_, Command::State) => return Ok(false),
        Event::Control(source, command) => (Origin::Control(source), Input::Control(command)),
        Event::LocalStep(up) => (
            Origin::Control(Source::LocalVoice),
            if up {
                Input::VolumeUp
            } else {
                Input::VolumeDown
            },
        ),
        Event::Key(contact) => {
            let key = match contact.code {
                114 => Input::VolumeDown,
                115 => Input::VolumeUp,
                _ => return Ok(false),
            };
            (Origin::Key(contact), key)
        }
    };
    let result = apply(state, input, write);
    // Drop repeated absolute reports so they cannot evict the cause of a change.
    if matches!(origin, Origin::Control(_)) && matches!(result, Ok(false)) {
        return result;
    }
    history.push(Record {
        at,
        origin,
        before,
        after: state.level,
        result: result.as_ref().copied().map_err(io::Error::kind),
    });
    result
}
