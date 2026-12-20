// SPDX-License-Identifier: GPL-2.0-only
//! The two S1 softvol controls created by S40. This is the Linux LP64 ALSA
//! control ABI. The ARM64 guest checks the layout against <sound/asound.h>.
use super::Control;
use std::io;

const MIXER: u32 = 2;
const BOOLEAN: u32 = 1;
const INTEGER: u32 = 2;
const USER_RW: u32 = (1 << 29) | 3;
const INACTIVE: u32 = 1 << 8;

#[repr(C)]
struct Card {
    index: i32,
    pad: i32,
    id: [u8; 16],
    other: [u8; 352],
}

#[repr(C)]
#[derive(Clone, Copy, Eq, PartialEq)]
struct Id {
    numid: u32,
    iface: u32,
    device: u32,
    subdevice: u32,
    name: [u8; 44],
    index: u32,
}

#[repr(C)]
struct Info {
    id: Id,
    kind: u32,
    access: u32,
    count: u32,
    owner: i32,
    integer: [i64; 16],
    reserved: [u8; 64],
}

#[repr(C)]
struct Value {
    id: Id,
    indirect_and_padding: [u8; 8],
    integer: [i64; 128],
    reserved: [u8; 128],
}

const _: () = {
    assert!(size_of::<Card>() == 376);
    assert!(size_of::<Id>() == 64);
    assert!(size_of::<Info>() == 272);
    assert!(size_of::<Value>() == 1224);
    assert!(std::mem::offset_of!(Info, integer) == 80);
    assert!(std::mem::offset_of!(Value, integer) == 72);
};

fn identity(control: Control) -> Id {
    let label: &[u8] = match control {
        Control::Media => b"CMCC Media Playback Volume",
        Control::Mic => b"CMCC Mic Capture Switch",
    };
    let mut name = [0; 44];
    name[..label.len()].copy_from_slice(label);
    Id {
        numid: 0,
        iface: MIXER,
        device: 0,
        subdevice: 0,
        name,
        index: 0,
    }
}

fn validate(card: &Card, info: &Info, control: Control) -> io::Result<()> {
    let (kind, max) = match control {
        Control::Media => (INTEGER, 255),
        Control::Mic => (BOOLEAN, 1),
    };
    let mut expected = identity(control);
    expected.numid = info.id.numid;
    if card.index != 0
        || !card.id.starts_with(b"CMCCS1\0")
        || expected.numid == 0
        || info.id != expected
        || info.kind != kind
        || info.access & (USER_RW | INACTIVE) != USER_RW
        || info.count != 2
        || info.integer[..2] != [0, max]
    {
        return Err(io::Error::other("unexpected S1 mixer control"));
    }
    Ok(())
}

impl Value {
    fn new(id: Id) -> Self {
        Self {
            id,
            indirect_and_padding: [0; 8],
            integer: [0; 128],
            reserved: [0; 128],
        }
    }

    fn verify(&self, id: Id, expected: i64) -> io::Result<()> {
        if self.id != id || self.integer[..2] != [expected; 2] {
            return Err(io::Error::other("S1 mixer readback mismatch"));
        }
        Ok(())
    }
}

#[cfg(all(
    target_os = "linux",
    target_arch = "aarch64",
    target_pointer_width = "64"
))]
pub(super) fn apply(
    control: Control,
    setting: u8,
    client: &std::os::unix::net::UnixStream,
) -> io::Result<()> {
    use std::fs::File;
    use std::os::fd::AsRawFd;

    #[cfg(target_env = "musl")]
    type Request = std::ffi::c_int;
    #[cfg(not(target_env = "musl"))]
    type Request = std::ffi::c_ulong;
    #[repr(C)]
    struct PollFd {
        fd: i32,
        events: i16,
        revents: i16,
    }
    unsafe extern "C" {
        fn ioctl(fd: std::ffi::c_int, request: Request, ...) -> std::ffi::c_int;
        fn poll(fds: *mut PollFd, count: std::ffi::c_ulong, timeout: i32) -> i32;
    }
    fn checked(status: i32) -> io::Result<()> {
        if status < 0 {
            Err(io::Error::last_os_error())
        } else {
            Ok(())
        }
    }
    // A fresh fd avoids retaining stale numids when S40 or ALSA recreates the controls.
    let file = File::options()
        .read(true)
        .write(true)
        .open("/dev/snd/controlC0")?;
    let fd = file.as_raw_fd();
    let mut card = Card {
        index: 0,
        pad: 0,
        id: [0; 16],
        other: [0; 352],
    };
    let mut info = Info {
        id: identity(control),
        kind: 0,
        access: 0,
        count: 0,
        owner: 0,
        integer: [0; 16],
        reserved: [0; 64],
    };
    // SAFETY: each fixed UAPI request uses its matching fully initialized repr(C)
    // object. The kernel copies its bytes synchronously. No indirect pointers.
    unsafe {
        checked(ioctl(fd, 0x81785501_u32 as Request, &mut card as *mut Card))?;
        checked(ioctl(fd, 0xc1105511_u32 as Request, &mut info as *mut Info))?;
    }
    validate(&card, &info, control)?;
    let setting = i64::from(setting);
    let mut write = Value::new(info.id);
    write.integer[..2].fill(setting);
    let mut read = Value::new(info.id);
    // Go half-closes each frame. Linux reports POLLHUP only after the peer
    // also closes its read half (e.g. on timeout). Discard abandoned queued
    // requests immediately before commit. This cannot cancel an in-flight ioctl.
    let mut peer = PollFd {
        fd: client.as_raw_fd(),
        events: 0,
        revents: 0,
    };
    // SAFETY: one initialized struct pollfd, no wait, no pointer retained.
    if unsafe { poll(&mut peer, 1, 0) } != 0 {
        return Err(io::ErrorKind::ConnectionAborted.into());
    }
    // SAFETY: ELEM_WRITE and ELEM_READ both take the LP64 Value layout above.
    // Read back separately. A partial/mismatched result must never be retried.
    unsafe {
        checked(ioctl(
            fd,
            0xc4c85513_u32 as Request,
            &mut write as *mut Value,
        ))?;
        checked(ioctl(
            fd,
            0xc4c85512_u32 as Request,
            &mut read as *mut Value,
        ))?;
    }
    read.verify(info.id, setting)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_the_declared_stereo_softvol_is_accepted() {
        let mut card = Card {
            index: 0,
            pad: 0,
            id: [0; 16],
            other: [0; 352],
        };
        card.id[..6].copy_from_slice(b"CMCCS1");
        let mut info = Info {
            id: identity(Control::Media),
            kind: INTEGER,
            access: USER_RW,
            count: 2,
            owner: 0,
            integer: [0; 16],
            reserved: [0; 64],
        };
        info.integer[1] = 255;
        assert!(validate(&card, &info, Control::Media).is_err());
        info.id.numid = 71;
        validate(&card, &info, Control::Media).unwrap();
        assert!(validate(&card, &info, Control::Mic).is_err());
        info.id = identity(Control::Mic);
        info.id.numid = 72;
        info.kind = BOOLEAN;
        assert!(validate(&card, &info, Control::Mic).is_err());
        info.integer[1] = 1;
        validate(&card, &info, Control::Mic).unwrap();
        for access in [0, 3, USER_RW | INACTIVE, USER_RW - 1] {
            info.access = access;
            assert!(validate(&card, &info, Control::Mic).is_err());
        }
        info.access = USER_RW;
        info.count = 1;
        assert!(validate(&card, &info, Control::Mic).is_err());
        info.count = 2;
        card.id[6] = b'X';
        assert!(validate(&card, &info, Control::Mic).is_err());
    }

    #[test]
    fn both_channels_and_the_same_id_must_read_back() {
        let id = identity(Control::Media);
        let mut value = Value::new(id);
        value.integer[0] = 255;
        assert!(value.verify(id, 255).is_err());
        value.integer[1] = 255;
        value.verify(id, 255).unwrap();
        assert!(value.verify(identity(Control::Mic), 255).is_err());
    }
}
