// SPDX-License-Identifier: GPL-2.0-only
//! S1 media-volume policy. The caller serializes commands and owns all hardware I/O.
use super::{Command, Mute, State, Volume};
use std::io;

mod contacts;
#[cfg(all(target_os = "linux", target_arch = "aarch64"))]
pub(super) use contacts::linux::Keys;
mod history;
mod wire;
pub(super) use history::History;

use super::gain::{GAINS, STEPS, boundary, mixer};

pub(super) fn step(percent: u8) -> u8 {
    if percent == 0 {
        return 0;
    }
    ((u16::from(percent) * u16::from(STEPS) + 50) / 100).max(1) as u8
}

// Only a physical contact or a private local voice intent can step. Public controls are absolute.
enum Input {
    Control(Command),
    VolumeUp,
    VolumeDown,
}

fn restore(saved: Option<State>, initial: u8) -> State {
    let mut state = saved
        .filter(|s| (1..=100).contains(&s.percent))
        .unwrap_or(State {
            level: 0,
            percent: boundary(4),
            step: 4,
            media_muted: false,
            // A bad volume field must never undo an independent privacy setting.
            mic_muted: saved.is_some_and(|s| s.mic_muted),
            mic_pending: false,
        });
    if !(1..=STEPS).contains(&state.step) {
        // Early audio.json stored the gain, not the position of the slider.
        let (index, _) = GAINS
            .iter()
            .enumerate()
            .min_by_key(|(_, gain)| gain.abs_diff(state.percent))
            .unwrap();
        state.percent = boundary(index as u8 + 1);
    }
    if (1..=100).contains(&initial) {
        state.percent = initial;
        state.media_muted = false;
    }
    state.step = step(state.percent);
    state.level = if state.media_muted { 0 } else { state.percent };
    state
}

struct Plan {
    next: State,
    write: Option<u8>,
}

fn plan(current: State, input: Input) -> io::Result<Plan> {
    let mut next = current;
    let target = match input {
        Input::Control(Command::State) => {
            return Ok(Plan {
                next: current,
                write: None,
            });
        }
        // Microphone writes have their own gate and hardware readback.
        Input::Control(Command::Microphone(_)) => return Err(io::ErrorKind::InvalidInput.into()),
        Input::Control(Command::Mute(Mute { muted })) => {
            next.media_muted = muted;
            None
        }
        Input::Control(Command::Volume(Volume { percent })) => {
            if percent > 100 {
                return Err(io::ErrorKind::InvalidInput.into());
            }
            Some(percent)
        }
        Input::VolumeUp => Some(
            (1..=STEPS)
                .map(boundary)
                .find(|&p| p > current.level)
                .unwrap_or(100),
        ),
        Input::VolumeDown => Some(
            (1..=STEPS)
                .rev()
                .map(boundary)
                .find(|&p| p < current.level)
                .unwrap_or(0),
        ),
    };
    if let Some(percent) = target {
        next.media_muted = percent == 0;
        if percent != 0 {
            next.percent = percent;
            next.step = step(percent);
        }
    }
    next.level = if next.media_muted { 0 } else { next.percent };
    Ok(Plan {
        next,
        write: (next.level != current.level).then(|| mixer(next.level)),
    })
}

/// Return true only after a successful change, so callers can gate saves and notifications.
fn apply(
    state: &mut State,
    input: Input,
    write: impl FnOnce(u8) -> io::Result<()>,
) -> io::Result<bool> {
    let plan = plan(*state, input)?;
    if let Some(value) = plan.write {
        write(value)?;
    }
    let changed = plan.next != *state;
    *state = plan.next;
    Ok(changed)
}

#[cfg(test)]
mod simulated;
#[cfg(test)]
mod tests;
