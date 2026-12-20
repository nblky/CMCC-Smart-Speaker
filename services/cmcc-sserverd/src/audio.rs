// SPDX-License-Identifier: GPL-2.0-only
//! Shared audio contract for local HTTP, MCP and board adapters.
use serde::{Deserialize, Serialize};
use std::io;

mod gain;
pub mod legacy;
pub mod mixer;
mod policy;

#[derive(Clone, Copy, Debug, Deserialize, Eq, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct State {
    level: u8,
    percent: u8,
    step: u8,
    media_muted: bool,
    mic_muted: bool,
    // Volatile privacy gate. A failed ALSA commit is not a confirmed mute.
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    mic_pending: bool,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Volume {
    pub percent: u8,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Mute {
    pub muted: bool,
}

pub enum Command {
    State,
    Volume(Volume),
    Mute(Mute),
    Microphone(Mute),
}

/// Only the selected backend may apply a command. Transports never retry writes.
pub trait Backend {
    fn request(&self, command: Command) -> io::Result<State>;
}
