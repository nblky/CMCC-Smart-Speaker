// SPDX-License-Identifier: GPL-2.0-only
//! S1 ADC keys share a contact. Wait for the ladder to settle before selecting a key.
use std::time::Duration;

pub(super) const MIN_HOLD: Duration = Duration::from_millis(55);
#[cfg(any(test, all(target_os = "linux", target_arch = "aarch64")))]
const QUIET: Duration = Duration::from_millis(75);

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) struct Contact {
    pub code: u16,
    pub held: Duration,
}

#[cfg(any(test, all(target_os = "linux", target_arch = "aarch64")))]
pub(super) enum Event {
    Press(u16),
    Release(u16),
    Repeat,
    SyncDropped,
    SyncReport,
    Timer,
}

#[cfg(any(test, all(target_os = "linux", target_arch = "aarch64")))]
#[derive(Default)]
pub(super) struct Filter {
    active: Option<(u16, Duration)>,
    longest: Option<Contact>,
    pub deadline: Option<Duration>,
    dropping: bool,
}

#[cfg(any(test, all(target_os = "linux", target_arch = "aarch64")))]
impl Filter {
    /// Feed ordered events and timer expirations from a single monotonic clock.
    pub fn observe(&mut self, now: Duration, event: Event) -> Option<Contact> {
        if matches!(event, Event::SyncDropped) {
            *self = Self {
                dropping: true,
                ..Self::default()
            };
            return None;
        }
        if self.dropping {
            self.dropping = !matches!(event, Event::SyncReport);
            return None;
        }
        // A new event may arrive before a delayed timer callback is dispatched.
        let ready = if self.deadline.is_some_and(|d| now >= d) {
            self.deadline = None;
            self.longest.take().filter(|key| key.held >= MIN_HOLD)
        } else {
            None
        };
        match event {
            Event::Press(code) => {
                self.active = Some((code, now));
                self.deadline = None;
            }
            Event::Release(code) => {
                if let Some((key, start)) = self.active
                    && key == code
                {
                    self.active = None;
                    let held = now.saturating_sub(start);
                    if self.longest.is_none_or(|best| held > best.held) {
                        self.longest = Some(Contact { code, held });
                    }
                    self.deadline = Some(now.saturating_add(QUIET));
                }
            }
            Event::Repeat | Event::SyncReport | Event::SyncDropped | Event::Timer => {}
        }
        ready
    }
}

#[cfg(all(target_os = "linux", target_arch = "aarch64"))]
pub(in crate::audio) mod linux;
