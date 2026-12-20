// SPDX-License-Identifier: GPL-2.0-only
//! Shared by the S1 hardware writer and the reference policy tests.
pub(super) const GAINS: [u8; 12] = [25, 33, 40, 48, 60, 69, 74, 80, 86, 92, 94, 100];
pub(super) const STEPS: u8 = GAINS.len() as u8;

pub(super) fn boundary(index: u8) -> u8 {
    let count = u16::from(STEPS);
    ((u16::from(index) * 100 + count / 2) / count) as u8
}

// Linear interpolation in tenths of a dB above -60 dB. Round once at the ALSA scale.
pub(super) fn mixer(level: u8) -> u8 {
    let (mut left, mut low) = (0, 0);
    for (i, gain) in GAINS.iter().copied().enumerate() {
        let right = boundary(i as u8 + 1);
        let high = u32::from(gain.min(50)) * 8 + u32::from(gain.saturating_sub(50)) * 4;
        if level <= right {
            let weighted = low * u32::from(right - level) + high * u32::from(level - left);
            let scale = 600 * u32::from(right - left);
            return ((weighted * 255 + scale / 2) / scale) as u8;
        }
        (left, low) = (right, high);
    }
    unreachable!("validated media level must be at most 100")
}
