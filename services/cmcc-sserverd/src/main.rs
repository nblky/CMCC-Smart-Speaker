// SPDX-License-Identifier: GPL-2.0-only
mod audio;
mod http;
#[cfg(feature = "mcp")]
mod mcp;
mod runtime;

use std::env;
use std::fs::{self, DirBuilder};
use std::io;
use std::os::unix::fs::{DirBuilderExt, PermissionsExt};
use std::path::PathBuf;

const MODEL: &str = "CMCC-S1";
const VERSION: &str = env!("CARGO_PKG_VERSION");

fn main() -> io::Result<()> {
    let args: Vec<_> = env::args_os().skip(1).collect();
    match args.as_slice() {
        [arg] if arg == "--version" => {
            println!("cmcc-sserverd {VERSION} ({MODEL})");
            return Ok(());
        }
        [] => (),
        [arg] if arg == "--s1-mixer" => (),
        #[cfg(feature = "mcp")]
        [arg] if arg == "--mcp-stdio" => (),
        _ => return Err(io::Error::other("unsupported argument")),
    }
    if env::var("CMCC_MODEL").as_deref() != Ok(MODEL) {
        return Err(io::Error::other("requires CMCC_MODEL=CMCC-S1"));
    }
    let dir = env::var_os("CMCC_SSERVERD_RUN_DIR")
        .map(PathBuf::from)
        .unwrap_or_else(|| PathBuf::from("/run/cmcc-sserverd"));
    match DirBuilder::new().mode(0o700).create(&dir) {
        Err(e) if e.kind() == io::ErrorKind::AlreadyExists => (),
        result => result?,
    }
    let meta = fs::symlink_metadata(&dir)?;
    if !meta.is_dir() || meta.permissions().mode() & 0o077 != 0 {
        return Err(io::Error::other(
            "private runtime directory required (0700)",
        ));
    }
    let backend = env::var_os("CMCC_S1_AUDIO_SOCKET")
        .map(PathBuf::from)
        .unwrap_or_else(|| PathBuf::from("/run/cmcc-media-volume.sock"));
    let audio = audio::legacy::GoAudio::new(&dir, &backend);
    #[cfg(feature = "mcp")]
    if args.first().is_some_and(|arg| arg == "--mcp-stdio") {
        return mcp::serve(&audio);
    }
    // A dedicated worker breaks the API -> Go state -> S1 hardware dependency.
    // It never calls the API or takes the Go state lock.
    let events = if args.first().is_some_and(|arg| arg == "--s1-mixer") {
        Some(audio::mixer::start(&dir)?)
    } else {
        None
    };
    http::serve(&dir, &audio, events.as_ref())
}
