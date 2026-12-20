// SPDX-License-Identifier: GPL-2.0-only
//! A bounded snapshot on request. No sampler, process enumeration or PCM.
use serde_json::{Value, json};
use std::fs::{self, File};
use std::io::Read;
use std::path::{Path, PathBuf};

fn read(path: &Path, limit: usize) -> Option<String> {
    let mut value = String::new();
    File::open(path)
        .ok()?
        .take(limit as u64 + 1)
        .read_to_string(&mut value)
        .ok()?;
    (value.len() <= limit).then_some(value)
}

fn version(path: &Path) -> Option<String> {
    let mut value = read(path, 96)?;
    value.truncate(value.trim_end().len());
    (!value.is_empty()
        && value
            .bytes()
            .all(|c| c.is_ascii_alphanumeric() || b".+_-".contains(&c)))
    .then_some(value)
}

fn kib(data: &str, field: &str) -> Option<u32> {
    let mut values = data.lines().filter_map(|line| line.strip_prefix(field));
    let mut parts = values.next()?.split_ascii_whitespace();
    let number = parts.next()?.parse().ok()?;
    (parts.next()? == "kB" && parts.next().is_none() && values.next().is_none()).then_some(number)
}

fn process(root: &Path, pid_path: &str, executable: &str) -> Option<PathBuf> {
    let pid = read(&root.join(pid_path), 16)?.trim().parse::<u32>().ok()?;
    let path = root.join(format!("proc/{pid}"));
    // Stale PID files survive SIGKILL. Ignore dead or recycled processes.
    (pid > 1 && fs::read_link(path.join("exe")).ok()? == Path::new(executable)).then_some(path)
}

fn voice_phase(root: &Path) -> &'static str {
    if process(
        root,
        "run/cmcc-ha/voice.pid",
        "/usr/bin/linux-voice-assistant-cpp",
    )
    .is_none()
    {
        return "offline";
    }
    match root.join("run/cmcc-mic-muted").try_exists() {
        Ok(true) => return "muted",
        Err(_) => return "offline",
        Ok(false) => (),
    }
    let data = read(&root.join("run/cmcc-ha-data/voice-state"), 256);
    let phase = data
        .as_deref()
        .and_then(|s| s.split_ascii_whitespace().next());
    ["idle", "listening", "thinking", "speaking", "error"]
        .into_iter()
        .find(|&value| Some(value) == phase)
        .unwrap_or("offline")
}

pub fn snapshot(root: &Path) -> Option<Value> {
    let memory = read(&root.join("proc/meminfo"), 8192)?;
    let total = kib(&memory, "MemTotal:")?;
    let available = kib(&memory, "MemAvailable:")?;
    if total == 0 || total > 256 * 1024 || available > total {
        return None;
    }
    let anon = process(root, "run/cmcc-kws.pid", "/usr/bin/cmcc-kws")
        .and_then(|p| read(&p.join("status"), 8192))
        .and_then(|s| kib(&s, "RssAnon:"))
        .filter(|&n| n <= total);
    Some(json!({
        "version": crate::VERSION,
        "firmware": version(&root.join("etc/cmcc-release"))?,
        "kernel": version(&root.join("proc/sys/kernel/osrelease"))?,
        "totalKiB": total, "availableKiB": available, "kwsAnonKiB": anon,
        "voicePhase": voice_phase(root),
    }))
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::os::unix::fs::symlink;

    #[test]
    fn reject_bad_units_and_duplicate_fields() {
        for data in [
            "",
            "MemTotal: -2 kB",
            "MemTotal: 35 MB",
            "MemTotal: 1 kB extra",
            "MemTotal: 1 kB\nMemTotal: 2 kB",
        ] {
            assert_eq!(kib(data, "MemTotal:"), None);
        }
        assert_eq!(kib("MemTotal:   2 kB\nMemFree: 1 kB", "MemTotal:"), Some(2));
    }

    #[test]
    fn bounded_public_snapshot_and_stale_pid() {
        let dir = std::env::temp_dir().join(format!("s1-runtime-{}", std::process::id()));
        fs::create_dir(&dir).unwrap();
        let put = |path: &str, data: &str| {
            let file = dir.join(path);
            fs::create_dir_all(file.parent().unwrap()).unwrap();
            fs::write(file, data).unwrap();
        };
        put(
            "proc/meminfo",
            "MemTotal: 224000 kB\nMemAvailable: 70000 kB\n",
        );
        put("proc/sys/kernel/osrelease", "7.3.10-cmcc-s1\n");
        put("etc/cmcc-release", "dev-s1rust.7\n");
        put("run/cmcc-ha/voice.pid", "37\n");
        put("run/cmcc-ha-data/voice-state", "listening private");
        put("run/cmcc-kws.pid", "45\n");
        put("proc/45/status", "Name: private\nRssAnon:\t24576 kB\n");
        fs::create_dir(dir.join("proc/37")).unwrap();
        symlink(
            "/usr/bin/linux-voice-assistant-cpp",
            dir.join("proc/37/exe"),
        )
        .unwrap();
        symlink("/usr/bin/cmcc-kws", dir.join("proc/45/exe")).unwrap();
        let state = snapshot(&dir).unwrap();
        let spec: Value =
            serde_json::from_str(include_str!("../../../docs/s1-rust/openapi.json")).unwrap();
        let mut expected = spec["paths"]["/api/v1/device/runtime"]["get"]["responses"]["200"]["content"]["application/json"]["example"].clone();
        expected["firmware"] = json!("dev-s1rust.7");
        assert_eq!(state, expected);
        assert_eq!(state["voicePhase"], "listening");
        assert_eq!(state["kwsAnonKiB"], 24576);
        assert!(!state.to_string().contains("private"));
        put("run/cmcc-mic-muted", "");
        put("run/cmcc-kws.pid", "37");
        let state = snapshot(&dir).unwrap();
        assert!(state["kwsAnonKiB"].is_null());
        assert_eq!(state["voicePhase"], "muted");
        put("run/cmcc-ha/voice.pid", "../../bad");
        assert_eq!(snapshot(&dir).unwrap()["voicePhase"], "offline");
        put("proc/meminfo", "MemTotal: 100 kB\nMemAvailable: 120 kB");
        assert!(snapshot(&dir).is_none());
        put(
            "proc/meminfo",
            &format!(
                "MemTotal: 100 kB\nMemAvailable: 20 kB\n{}",
                "x".repeat(8192)
            ),
        );
        assert!(snapshot(&dir).is_none());
        fs::remove_dir_all(dir).unwrap();
    }
}
