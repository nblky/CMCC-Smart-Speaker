// SPDX-License-Identifier: GPL-2.0-only
//! Private S1 mixer protocol. The gateway holds its state lock until the reply.
//! Never retain a second copy of the current media state across transactions.
use super::contacts::{Contact, MIN_HOLD};
use super::history::{CAPACITY, Event, History, Origin, Source, dispatch};
use super::{Command, Mute, STEPS, State, Volume, boundary, mixer, restore, step};
use std::io::{self, Write};
use std::time::{Duration, SystemTime};

const INVALID: io::ErrorKind = io::ErrorKind::InvalidInput;

fn timestamp() -> Duration {
    SystemTime::now()
        .duration_since(SystemTime::UNIX_EPOCH)
        .unwrap_or_default()
}

fn state(percent: u8, muted: bool) -> State {
    State {
        percent,
        step: step(percent),
        level: if muted { 0 } else { percent },
        media_muted: muted,
        mic_muted: false,
        mic_pending: false,
    }
}

fn event(source: u8, op: u8, value: u8, held: u32) -> io::Result<Event> {
    let held = Duration::from_millis(held.into());
    if op == b'K' {
        if matches!(source, 114 | 115) && value == 0 && held >= MIN_HOLD {
            return Ok(Event::Key(Contact {
                code: source.into(),
                held,
            }));
        }
        return Err(INVALID.into());
    }
    if !held.is_zero() {
        return Err(INVALID.into());
    }
    // Private, authenticated local intent. No absolute level, hold, or replay.
    if source == 9 && op == b'J' && value <= 1 {
        return Ok(Event::LocalStep(value == 1));
    }
    let source = match source {
        1 => Source::Http,
        2 => Source::Gateway,
        3 => Source::TrVolume,
        4 => Source::Socket,
        5 => Source::Airplay,
        6 => Source::Bluetooth,
        7 if matches!(op, b'V' | b'M') => Source::EspHome,
        8 if matches!(op, b'V' | b'M') => Source::Sendspin,
        _ => return Err(INVALID.into()),
    };
    let command = match (op, value) {
        (b'V', percent @ 0..=100) => Command::Volume(Volume { percent }),
        (b'S', n) if n < STEPS => Command::Volume(Volume {
            percent: boundary(n + 1),
        }),
        (b'M', 0 | 1) => Command::Mute(Mute { muted: value != 0 }),
        _ => return Err(INVALID.into()),
    };
    Ok(Event::Control(source, command))
}

impl History {
    pub(in crate::audio) fn media(
        &mut self,
        frame: &[u8],
        write: impl FnOnce(u8) -> io::Result<()>,
    ) -> io::Result<[u8; 5]> {
        let result = match *frame {
            [b'B', percent, saved_step, muted @ 0..=1, initial @ 0..=100] => {
                let saved = State {
                    step: saved_step,
                    ..state(percent, muted != 0)
                };
                let restored = restore(Some(saved), initial);
                write(mixer(restored.level))?;
                restored
            }
            [
                b'P',
                percent @ 1..=100,
                muted @ 0..=1,
                source,
                op,
                value,
                a,
                b,
                c,
                d,
            ] => {
                let mut current = state(percent, muted != 0);
                let input = event(source, op, value, u32::from_le_bytes([a, b, c, d]))?;
                dispatch(&mut current, self, timestamp(), input, write)?;
                current
            }
            _ => return Err(INVALID.into()),
        };
        Ok([
            b'+',
            result.level,
            result.percent,
            result.step,
            result.media_muted.into(),
        ])
    }

    pub(in crate::audio) fn phase(&mut self, phase: u8) -> io::Result<()> {
        self.record_phase(timestamp(), phase)
    }

    pub(in crate::audio) fn report(&self, out: &mut impl Write) -> io::Result<()> {
        // A fixed 16-byte record. No free-form strings or raw client addresses.
        // The count lets the gateway reject a partial transfer, including at a record boundary.
        let mut buf = [0u8; 2 + CAPACITY * 16];
        buf[0] = b'+';
        let mut count = 0;
        for (entry, row) in self.entries().zip(buf[2..].chunks_exact_mut(16)) {
            let (source, held) = match entry.origin {
                Origin::Control(s) => (s as u8, 0),
                Origin::Key(key) => (key.code as u8, key.held.as_millis() as u32),
                Origin::Voice(phase) => (128 + phase, 0),
            };
            count += 1;
            row[..8].copy_from_slice(&(entry.at.as_millis() as u64).to_le_bytes());
            row[8..12].copy_from_slice(&held.to_le_bytes());
            row[12..].copy_from_slice(&[
                source,
                entry.before,
                entry.after,
                entry.result.is_err().into(),
            ]);
        }
        buf[1] = count as u8;
        out.write_all(&buf[..2 + count * 16])
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn media(history: &mut History, frame: &[u8], expected: Option<u8>) -> [u8; 5] {
        let mut gain = None;
        let reply = history
            .media(frame, |value| {
                gain = Some(value);
                Ok(())
            })
            .unwrap();
        assert_eq!(gain, expected.map(mixer), "frame {frame:?}");
        reply
    }

    #[test]
    fn boot_writes_once_even_when_muted_and_migrates_legacy_gain() {
        let mut history = History::default();
        for (frame, expected) in [
            ([0, 0, 0, 0], [33, 33, 4, 0]),
            ([60, 7, 0, 0], [60, 60, 7, 0]),
            ([60, 0, 0, 0], [42, 42, 5, 0]),
            ([60, 0, 1, 0], [0, 42, 5, 1]),
            ([60, 0, 1, 19], [19, 19, 2, 0]),
            ([8, 1, 1, 0], [0, 8, 1, 1]),
        ] {
            let [percent, step, muted, initial] = frame;
            let reply = media(
                &mut history,
                &[b'B', percent, step, muted, initial],
                Some(expected[0]),
            );
            assert_eq!(reply[1..], expected);
        }
        assert_eq!(history.entries().count(), 0);
    }

    #[test]
    fn absolute_levels_steps_mute_and_noop_reports() {
        let mut h = History::default();
        for level in 0..=100 {
            let p = if level == 0 { 40 } else { level };
            let frame = [b'P', 40, 0, 1, b'V', level, 0, 0, 0, 0];
            assert_eq!(
                media(&mut h, &frame, (level != 40).then_some(level)),
                [b'+', level, p, step(p), u8::from(level == 0)]
            );
        }
        for n in 0..STEPS {
            let frame = [b'P', 40, 0, 2, b'S', n, 0, 0, 0, 0];
            let p = boundary(n + 1);
            assert_eq!(media(&mut h, &frame, Some(p)), [b'+', p, p, n + 1, 0]);
        }
        let mut h = History::default();
        for (old, muted, level) in [(0, 1, 0), (1, 1, 0), (1, 0, 40), (0, 0, 40)] {
            let frame = [b'P', 40, old, 3, b'M', muted, 0, 0, 0, 0];
            assert_eq!(
                media(&mut h, &frame, (old != muted).then_some(level)),
                [b'+', level, 40, 5, muted]
            );
        }
        for source in 1..=8 {
            let _ = media(&mut h, &[b'P', 40, 0, source, b'V', 40, 0, 0, 0, 0], None);
        }
        assert_eq!(h.entries().count(), 2);
    }

    #[test]
    fn satellite_sources_reach_the_log_without_generating_relative_steps() {
        let mut h = History::default();
        for (id, label) in [(7, "esphome"), (8, "sendspin")] {
            for (op, value, level) in [(b'V', 25, 25), (b'M', 1, 0)] {
                let frame = [b'P', 40, 0, id, op, value, 0, 0, 0, 0];
                assert_eq!(media(&mut h, &frame, Some(level))[1], level);
                let snapshot = h.snapshot();
                let item = snapshot["events"].as_array().unwrap().last().unwrap();
                assert_eq!(item["source"], label);
                assert_eq!(item["after"], level);
                assert!(item.get("heldMs").is_none());
            }
        }
        assert_eq!(h.entries().count(), 4);
    }

    #[test]
    fn local_steps_have_their_own_source_and_no_hold_or_absolute_level() {
        let mut history = History::default();
        for (value, expected) in [(1, 25), (0, 17)] {
            let frame = [b'P', 18, 0, 9, b'J', value, 0, 0, 0, 0];
            assert_eq!(media(&mut history, &frame, Some(expected))[1], expected);
        }
        assert_eq!(history.snapshot()["events"][0]["source"], "local-voice");
        for (id, op, value, held) in [
            (9, b'V', 99, 0),
            (9, b'J', 2, 0),
            (9, b'J', 1, 55),
            (7, b'J', 1, 0),
        ] {
            assert!(event(id, op, value, held).is_err());
        }
    }

    #[test]
    fn only_qualified_contacts_can_step_and_limits_are_still_reported() {
        let mut h = History::default();
        for (level, key, next) in [(40, 115, 42), (42, 114, 33), (100, 115, 100)] {
            let frame = [b'P', level, 0, key, b'K', 0, 55, 0, 0, 0];
            assert_eq!(
                media(&mut h, &frame, (level != next).then_some(next))[1],
                next
            );
        }
        assert_eq!(h.entries().count(), 3);
        for (source, op, value, held) in [
            (115, b'K', 0, 54),
            (114, b'K', 1, 55),
            (1, b'K', 0, 55),
            (115, b'V', 99, 0),
            (114, b'M', 0, 0),
            (9, b'V', 90, 0),
            (7, b'S', 3, 0),
            (8, b'K', 0, 55),
            (1, b'V', 90, 1),
            (2, b'S', 12, 0),
            (3, b'M', 2, 0),
            (4, b'V', 101, 0),
            (5, b'+', 1, 0),
        ] {
            let frame = [b'P', 40, 0, source, op, value, held, 0, 0, 0];
            assert!(h.media(&frame, |_| panic!("invalid input wrote")).is_err());
        }
        assert_eq!(h.entries().count(), 3);
    }

    #[test]
    fn history_is_ordered_little_endian_and_retains_failures() {
        let mut h = History::default();
        for i in 0..34 {
            h.record_phase(Duration::from_millis(0x102030405 + i), (i % 6) as u8)
                .unwrap();
        }
        let _ = media(&mut h, &[b'P', 40, 0, 115, b'K', 0, 4, 3, 2, 1], Some(42));
        let failure = h.media(&[b'P', 42, 0, 2, b'V', 90, 0, 0, 0, 0], |_| {
            Err(io::ErrorKind::TimedOut.into())
        });
        assert_eq!(failure.unwrap_err().kind(), io::ErrorKind::TimedOut);
        let mut out = Vec::new();
        h.report(&mut out).unwrap();
        assert_eq!(out.len(), 2 + 32 * 16);
        assert_eq!(out[..2], [b'+', 32]);
        let rows: Vec<_> = out[2..].chunks_exact(16).collect();
        for (i, row) in rows[..30].iter().enumerate() {
            assert_eq!(row[..8], (0x102030405u64 + 4 + i as u64).to_le_bytes());
            assert_eq!(row[8..], [0, 0, 0, 0, 128 + (i as u8 + 4) % 6, 0, 0, 0]);
        }
        assert_eq!(rows[30][8..], [4, 3, 2, 1, 115, 40, 42, 0]);
        assert_eq!(rows[31][8..], [0, 0, 0, 0, 2, 42, 42, 1]);
    }
}
