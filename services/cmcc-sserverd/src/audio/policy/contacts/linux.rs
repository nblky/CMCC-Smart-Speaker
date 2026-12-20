// SPDX-License-Identifier: GPL-2.0-only
//! S1 evdev input shares the mixer poll loop. Never wait for the gateway: it
//! can itself be waiting for a mixer acknowledgment on this very thread.
use super::{Contact, Event, Filter};
use std::fs::{self, File};
use std::io::{self, Read};
use std::os::fd::AsRawFd;
use std::os::unix::fs::{FileTypeExt, OpenOptionsExt};
use std::os::unix::net::{UnixDatagram, UnixListener};
use std::path::Path;
use std::time::{Duration, Instant};

const MEDIA: &str = "/run/cmcc-media-volume.sock";
const INPUT_BYTES: usize = 24;
const _: () = assert!(size_of::<libc::input_event>() == INPUT_BYTES);
const EVIOCSCLOCKID: u32 = 0x400445a0;

fn now() -> io::Result<Duration> {
    let mut stamp = libc::timespec {
        tv_sec: 0,
        tv_nsec: 0,
    };
    // SAFETY: writable timespec and a constant Linux clock id.
    if unsafe { libc::clock_gettime(libc::CLOCK_MONOTONIC, &mut stamp) } != 0 {
        return Err(io::Error::last_os_error());
    }
    Ok(Duration::new(stamp.tv_sec as u64, stamp.tv_nsec as u32))
}

struct Device {
    input: File,
    notify: UnixDatagram,
    filter: Filter,
}

impl Device {
    fn find() -> io::Result<Self> {
        let mut found = None;
        for entry in fs::read_dir("/sys/class/input")? {
            let entry = entry?;
            let name = entry.file_name();
            let Some(number) = name.to_str().and_then(|s| s.strip_prefix("event")) else {
                continue;
            };
            if number.is_empty() || !number.bytes().all(|b| b.is_ascii_digit()) {
                continue;
            }
            let device = entry.path().join("device");
            if fs::read_to_string(device.join("name")).ok().as_deref() != Some("keys\n") {
                continue;
            }
            // adc-keys reports BUS_HOST. The virtual test device uses the same bus ID.
            if fs::read_to_string(device.join("id/bustype"))?.trim() != "0019" {
                continue;
            }
            if found.is_some() {
                return Err(io::Error::other("ambiguous S1 ADC"));
            }
            found = Some(Path::new("/dev/input").join(name));
        }
        let path = found.ok_or_else(|| io::Error::other("no S1 ADC"))?;
        let input = File::options()
            .read(true)
            .custom_flags(libc::O_NONBLOCK | libc::O_NOFOLLOW)
            .open(&path)?;
        if !input.metadata()?.file_type().is_char_device() {
            return Err(io::Error::other("invalid input node"));
        }
        // Confirm the opened device still has the S1 ladder's five keys.
        // The event number can be reused between checking sysfs and open().
        let mut bits = [0u8; 32];
        const EVIOCGBIT_KEY_32: u32 = 0x80204521;
        // SAFETY: the ioctl copies at most 32 bytes into this live buffer.
        if unsafe { libc::ioctl(input.as_raw_fd(), EVIOCGBIT_KEY_32 as _, bits.as_mut_ptr()) } < 0 {
            return Err(io::Error::last_os_error());
        }
        if ![114usize, 115, 164, 169, 248]
            .iter()
            .all(|&code| bits[code / 8] & (1 << (code % 8)) != 0)
        {
            return Err(io::Error::other("incomplete S1 key map"));
        }
        let clock = libc::CLOCK_MONOTONIC;
        // SAFETY: EVIOCSCLOCKID consumes a pointer to a 32-bit clock id. This
        // only selects timestamps for our own evdev file descriptor.
        if unsafe { libc::ioctl(input.as_raw_fd(), EVIOCSCLOCKID as _, &clock) } != 0 {
            return Err(io::Error::last_os_error());
        }
        let notify = UnixDatagram::unbound()?;
        notify.set_nonblocking(true)?;
        eprintln!("S1 ADC monotonic input {}", path.display());
        Ok(Self {
            input,
            notify,
            filter: Filter::default(),
        })
    }

    fn send(&self, kind: u8, contact: Contact, at: Duration) {
        let mut frame = [0u8; 16];
        frame[..4].copy_from_slice(&[b'K', b'1', kind, contact.code as u8]);
        let Ok(held) = u32::try_from(contact.held.as_millis()) else {
            return;
        };
        frame[4..8].copy_from_slice(&held.to_le_bytes());
        frame[8..].copy_from_slice(&(at.as_millis() as u64).to_le_bytes());
        // No retries: a missing receiver or a full queue must not replay a key.
        let _ = self.notify.send_to(&frame, MEDIA);
    }

    fn observe(&mut self, at: Duration, event: Event) {
        let deadline = self.filter.deadline;
        if let Some(key) = self.filter.observe(at, event) {
            self.send(1, key, deadline.unwrap_or(at));
        }
    }

    fn drain(&mut self) -> io::Result<()> {
        // A bounded batch keeps a noisy ladder from starving a pending mixer request.
        let mut bytes = [0u8; INPUT_BYTES * 32];
        let n = match self.input.read(&mut bytes) {
            Err(err) if err.kind() == io::ErrorKind::WouldBlock => return Ok(()),
            result => result?,
        };
        if n == 0 || !n.is_multiple_of(INPUT_BYTES) {
            return Err(io::ErrorKind::UnexpectedEof.into());
        }
        for row in bytes[..n].chunks_exact(INPUT_BYTES) {
            let sec = i64::from_le_bytes(row[0..8].try_into().unwrap());
            let us = i64::from_le_bytes(row[8..16].try_into().unwrap());
            let kind = u16::from_le_bytes(row[16..18].try_into().unwrap());
            let code = u16::from_le_bytes(row[18..20].try_into().unwrap());
            let value = i32::from_le_bytes(row[20..24].try_into().unwrap());
            if sec < 0 || !(0..1_000_000).contains(&us) {
                return Err(io::ErrorKind::InvalidData.into());
            }
            let at = Duration::new(sec as u64, us as u32 * 1000);
            let event = match (kind, code, value) {
                (0, 3, _) => Event::SyncDropped,
                (0, 0, _) => Event::SyncReport,
                (1, 114 | 115 | 164 | 169 | 248, 0 | 1) => {
                    if !self.filter.dropping {
                        self.send(
                            0,
                            Contact {
                                code,
                                held: Duration::ZERO,
                            },
                            at,
                        );
                    }
                    if value == 1 {
                        Event::Press(code)
                    } else {
                        Event::Release(code)
                    }
                }
                (1, _, 2) => Event::Repeat,
                _ => continue,
            };
            self.observe(at, event);
        }
        Ok(())
    }
}

const FIRST_RETRY: Duration = Duration::from_millis(500);

pub(in crate::audio) struct Keys {
    device: Option<Device>,
    next_scan: Instant,
    delay: Duration,
}

impl Keys {
    pub(in crate::audio) fn open() -> Self {
        let device = Device::find()
            .inspect_err(|err| eprintln!("S1 keys unavailable: {err}"))
            .ok();
        Self {
            device,
            next_scan: Instant::now() + FIRST_RETRY,
            delay: FIRST_RETRY,
        }
    }

    pub(in crate::audio) fn connected(&self) -> bool {
        self.device.is_some()
    }

    // No periodic wakeups when connected. A missing/removed ladder gets
    // bounded rediscovery even if the mixer socket is continuously busy.
    pub(in crate::audio) fn ready(&mut self, listener: &UnixListener) -> io::Result<bool> {
        let (fd, timeout) = match &self.device {
            Some(dev) => (
                dev.input.as_raw_fd(),
                match dev.filter.deadline {
                    None => None,
                    Some(end) => Some(end.saturating_sub(now()?)),
                },
            ),
            None => (
                -1,
                Some(self.next_scan.saturating_duration_since(Instant::now())),
            ),
        };
        let mut fds = [listener.as_raw_fd(), fd].map(|fd| libc::pollfd {
            fd,
            events: libc::POLLIN,
            revents: 0,
        });
        let timeout = timeout.map_or(-1, |d| {
            d.as_nanos().div_ceil(1_000_000).min(i32::MAX as u128) as i32
        });
        // SAFETY: the array has two writable entries for the entire call.
        // poll ignores negative descriptors while waiting for rediscovery.
        let result = unsafe { libc::poll(fds.as_mut_ptr(), fds.len() as _, timeout) };
        if result < 0 {
            let err = io::Error::last_os_error();
            return if err.kind() == io::ErrorKind::Interrupted {
                Ok(false)
            } else {
                Err(err)
            };
        }
        if let Some(dev) = &mut self.device {
            let disconnected =
                fds[1].revents & (libc::POLLERR | libc::POLLHUP | libc::POLLNVAL) != 0;
            if disconnected || (fds[1].revents & libc::POLLIN != 0 && dev.drain().is_err()) {
                // Drop the full filter along with the fd. A replacement must
                // never finish a press or timer from its predecessor.
                eprintln!("S1 keys disconnected");
                self.device = None;
                self.delay = FIRST_RETRY;
                self.next_scan = Instant::now() + FIRST_RETRY;
            } else if fds[1].revents & libc::POLLIN == 0 && dev.filter.deadline.is_some() {
                dev.observe(now()?, Event::Timer);
            }
        } else if Instant::now() >= self.next_scan {
            self.device = Device::find().ok();
            self.delay = (self.delay * 2).min(Duration::from_secs(30));
            self.next_scan = Instant::now() + self.delay;
        }
        Ok(fds[0].revents != 0)
    }
}
