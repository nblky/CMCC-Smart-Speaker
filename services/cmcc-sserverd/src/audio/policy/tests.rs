// SPDX-License-Identifier: GPL-2.0-only
use super::contacts::{Contact, Event::*, Filter};
use super::history::{Event, History, Origin, Source, dispatch};
use super::*;
use std::time::Duration;

fn set(percent: u8) -> Input {
    Input::Control(Command::Volume(Volume { percent }))
}

fn mute(muted: bool) -> Input {
    Input::Control(Command::Mute(Mute { muted }))
}

#[test]
fn all_levels_match_go_reference() {
    let mut rows = include_str!("../../../tests/fixtures/s1-volume.csv").lines();
    assert_eq!(rows.next(), Some("percent,step,down,up,mixer"));
    for percent in 0..=100 {
        let current = plan(restore(None, 0), set(percent)).unwrap().next;
        let down = plan(current, Input::VolumeDown).unwrap().next;
        let up = plan(current, Input::VolumeUp).unwrap().next;
        let actual = format!(
            "{},{},{},{},{}",
            current.level,
            step(current.level),
            down.level,
            up.level,
            mixer(current.level)
        );
        assert_eq!(rows.next(), Some(actual.as_str()), "input {percent}");
        if percent > 0 {
            assert_eq!(current.step, step(percent));
            assert_eq!(current.percent, percent);
        }
    }
    assert_eq!(rows.next(), None);
}

#[test]
fn zero_and_mute_retain_the_restore_point_but_keys_start_at_silence() {
    let mut original = restore(None, 41);
    original.mic_muted = true;
    for input in [set(0), mute(true)] {
        let change = plan(original, input).unwrap();
        assert_eq!(change.write, Some(0));
        let silent = change.next;
        assert_eq!(
            silent,
            State {
                level: 0,
                media_muted: true,
                ..original
            }
        );
        assert_eq!(plan(silent, mute(false)).unwrap().next, original);
        assert_eq!(plan(silent, Input::VolumeDown).unwrap().next, silent);
        assert_eq!(
            plan(silent, Input::VolumeUp).unwrap().next,
            restore(Some(original), 8)
        );
    }
}

#[test]
fn boot_preserves_legacy_curve_and_initial_volume_override() {
    let default = restore(None, 0);
    assert_eq!((default.level, default.step), (33, 4));
    let old = State {
        percent: 60,
        step: 0,
        media_muted: true,
        mic_muted: true,
        ..default
    };
    let saved = restore(Some(old), 0);
    assert_eq!((saved.level, saved.percent, saved.step), (0, 42, 5));
    assert!(saved.mic_muted && saved.media_muted);
    let forced = restore(Some(old), 19);
    assert_eq!((forced.level, forced.percent, forced.step), (19, 19, 2));
    assert!(forced.mic_muted && !forced.media_muted);
    assert_eq!(restore(Some(forced), 0), forced);
    let invalid = restore(
        Some(State {
            percent: 0,
            ..forced
        }),
        0,
    );
    assert_eq!(invalid.percent, default.percent);
    assert!(invalid.mic_muted);
}

#[test]
fn failed_or_invalid_writes_never_commit() {
    let mut current = restore(None, 40);
    let original = current;
    let error = apply(&mut current, set(101), |_| panic!("out of range")).unwrap_err();
    assert_eq!(error.kind(), io::ErrorKind::InvalidInput);
    assert_eq!(current, original);
    let error = apply(&mut current, Input::VolumeUp, |gain| {
        assert_eq!(gain, mixer(42));
        Err(io::ErrorKind::TimedOut.into())
    })
    .unwrap_err();
    assert_eq!(error.kind(), io::ErrorKind::TimedOut);
    assert_eq!(current, original);
}

#[test]
fn reads_and_equal_writes_do_not_advance_the_volume() {
    let mut state = restore(None, 40);
    for _ in 0..8 {
        for input in [Input::Control(Command::State), set(40), mute(false)] {
            assert!(!apply(&mut state, input, |_| panic!("redundant write")).unwrap());
        }
    }
    assert_eq!(state.level, 40);
    let mut writes = Vec::new();
    for level in [42, 50, 58, 67, 75, 83, 92, 100] {
        assert!(
            apply(&mut state, Input::VolumeUp, |gain| {
                writes.push(gain);
                Ok(())
            })
            .unwrap()
        );
        assert_eq!(state.level, level);
    }
    assert_eq!(writes.len(), 8);
    assert!(
        !apply(&mut state, Input::VolumeUp, |_| panic!(
            "already at maximum"
        ))
        .unwrap()
    );
    assert_eq!(plan(state, Input::VolumeDown).unwrap().next.level, 92);
}

fn ms(value: u64) -> Duration {
    Duration::from_millis(value)
}

#[test]
fn contact_thresholds_and_adc_transitions() {
    for held in [54, 55] {
        let mut keys = Filter::default();
        assert_eq!(keys.observe(ms(0), Press(115)), None);
        assert_eq!(keys.observe(ms(held), Release(115)), None);
        assert_eq!(keys.observe(ms(held + 74), Timer), None);
        assert_eq!(
            keys.observe(ms(held + 75), Timer),
            (held == 55).then_some(Contact {
                code: 115,
                held: ms(held)
            })
        );
        assert_eq!(keys.observe(ms(held + 76), Timer), None);
    }
    let mut keys = Filter::default();
    for (t, event) in [
        (0, Press(114)),
        (20, Release(114)),
        (30, Press(115)),
        (120, Release(115)),
        (130, Press(114)),
        (194, Release(114)),
        (195, Timer),
    ] {
        assert_eq!(keys.observe(ms(t), event), None);
    }
    assert_eq!(
        keys.observe(ms(269), Press(114)),
        Some(Contact {
            code: 115,
            held: ms(90)
        })
    );
    assert_eq!(keys.observe(ms(360), Release(114)), None);
    assert_eq!(
        keys.observe(ms(435), Timer),
        Some(Contact {
            code: 114,
            held: ms(91)
        })
    );
}

#[test]
fn rapid_mute_taps_never_accumulate_into_a_long_hold() {
    for other in [248, 164, 115] {
        let mut keys = Filter::default();
        for i in 0..100 {
            let key = if i % 2 == 0 { 248 } else { other };
            let at = i * 120;
            assert_eq!(keys.observe(ms(at), Press(key)), None);
            assert_eq!(keys.observe(ms(at + 90), Release(key)), None);
        }
        assert_eq!(
            keys.observe(ms(12_075), Timer),
            Some(Contact {
                code: 248,
                held: ms(90)
            })
        );
    }
}

#[test]
fn sync_loss_discards_pending_and_incomplete_contacts() {
    let mut keys = Filter::default();
    for (t, event) in [
        (0, Press(115)),
        (90, Release(115)),
        (91, SyncDropped),
        (100, Press(115)),
        (170, Timer),
        (200, SyncReport),
        (210, Release(115)),
        (300, Timer),
        (400, Press(115)),
        (460, SyncDropped),
        (470, SyncReport),
        (480, Release(115)),
        (600, Timer),
    ] {
        assert_eq!(keys.observe(ms(t), event), None);
    }
    assert_eq!(keys.observe(ms(700), Press(115)), None);
    assert_eq!(keys.observe(ms(760), Release(115)), None);
    assert_eq!(
        keys.observe(ms(835), Timer),
        Some(Contact {
            code: 115,
            held: ms(60)
        })
    );
}

#[test]
fn repeat_events_during_one_long_hold_yield_one_step_on_release() {
    let mut keys = Filter::default();
    keys.observe(ms(0), Press(115));
    for n in 1..=8 {
        assert_eq!(keys.observe(ms(n * 4000), Repeat), None);
    }
    assert_eq!(keys.observe(ms(33000), Release(115)), None);
    let key = keys.observe(ms(33075), Timer).unwrap();
    assert_eq!(key.held, ms(33000));
    let mut state = restore(None, 40);
    let mut history = History::default();
    assert!(
        dispatch(
            &mut state,
            &mut history,
            ms(33075),
            Event::Key(key),
            |_| Ok(())
        )
        .unwrap()
    );
    assert_eq!(state.level, 42);
    assert_eq!(history.entries().count(), 1);
    assert_eq!(keys.observe(ms(34000), Timer), None);
}

#[test]
fn voice_end_and_state_reports_cannot_step_the_volume() {
    let mut state = restore(None, 100);
    let mut history = History::default();
    let mut writes = Vec::new();
    let mut drive = |history: &mut History, at, event| {
        dispatch(&mut state, history, ms(at), event, |gain| {
            writes.push(gain);
            Ok(())
        })
        .unwrap()
    };
    history.record_phase(ms(0), 4).unwrap();
    assert!(drive(
        &mut history,
        10,
        Event::Control(Source::TrVolume, Command::Volume(Volume { percent: 40 }))
    ));
    history.record_phase(ms(20), 1).unwrap();
    for n in 1..=8 {
        assert!(!drive(
            &mut history,
            n * 100,
            Event::Control(Source::TrVolume, Command::State)
        ));
    }
    let mut keys = Filter::default();
    for i in 0..9 {
        let start = 4000 + i * 3500;
        assert_eq!(keys.observe(ms(start), Press(115)), None);
        assert_eq!(keys.observe(ms(start + 90), Release(115)), None);
        let key = keys.observe(ms(start + 165), Timer).unwrap();
        assert_eq!(drive(&mut history, start + 165, Event::Key(key)), i < 8);
    }
    assert_eq!(writes.len(), 9);
    let records: Vec<_> = history.entries().collect();
    assert_eq!(records.len(), 12);
    assert_eq!(records[1].origin, Origin::Control(Source::TrVolume));
    assert_eq!(records[2].origin, Origin::Voice(1));
    assert_eq!(records[3].before, 40);
    for (record, level) in records[3..]
        .iter()
        .zip([42, 50, 58, 67, 75, 83, 92, 100, 100])
    {
        assert_eq!(
            record.origin,
            Origin::Key(Contact {
                code: 115,
                held: ms(90)
            })
        );
        assert_eq!(record.after, level);
    }
    assert_eq!(records[11].result, Ok(false));
}

#[test]
fn history_is_bounded_and_retains_failed_control_sources() {
    let mut history = History::default();
    let mut state = restore(None, 40);
    for i in 0..33 {
        history
            .record_phase(ms(i), if i % 2 == 0 { 4 } else { 1 })
            .unwrap();
    }
    for (i, source) in [Source::Http, Source::Gateway, Source::Socket]
        .into_iter()
        .enumerate()
    {
        let event = Event::Control(source, Command::Mute(Mute { muted: true }));
        let error = dispatch(&mut state, &mut history, ms(33 + i as u64), event, |_| {
            Err(io::ErrorKind::TimedOut.into())
        })
        .unwrap_err();
        assert_eq!(error.kind(), io::ErrorKind::TimedOut);
        let record = history.entries().last().unwrap();
        assert_eq!(record.origin, Origin::Control(source));
        assert_eq!(record.result, Err(io::ErrorKind::TimedOut));
        assert_eq!((record.before, record.after), (40, 40));
    }
    assert_eq!(history.overwritten, 4);
    assert_eq!(
        history.entries().map(|event| event.at).collect::<Vec<_>>(),
        (4..36).map(ms).collect::<Vec<_>>()
    );
}

#[test]
fn web_snapshot_matches_contract_without_addresses_or_speech() {
    let mut h = History::default();
    let mut state = restore(None, 24);
    let at = Duration::from_millis;
    h.record_phase(at(1000), 4).unwrap();
    let set_volume = |source, percent| Event::Control(source, Command::Volume(Volume { percent }));
    dispatch(
        &mut state,
        &mut h,
        at(1800),
        set_volume(Source::Gateway, 90),
        |_| Err(io::ErrorKind::TimedOut.into()),
    )
    .unwrap_err();
    dispatch(
        &mut state,
        &mut h,
        at(2010),
        set_volume(Source::TrVolume, 33),
        |_| Ok(()),
    )
    .unwrap();
    let key = |held| Event::Key(contacts::Contact { code: 115, held });
    dispatch(&mut state, &mut h, at(2500), key(at(125)), |_| Ok(())).unwrap();
    dispatch(
        &mut state,
        &mut h,
        at(6500),
        Event::LocalStep(false),
        |_| Ok(()),
    )
    .unwrap();
    let spec: serde_json::Value =
        serde_json::from_str(include_str!("../../../../../docs/s1-rust/openapi.json")).unwrap();
    assert_eq!(
        h.snapshot(),
        spec["paths"]["/api/v1/audio/events"]["get"]["responses"]["200"]["content"]["application/json"]
            ["example"]
    );
    for n in 0..33 {
        dispatch(
            &mut state,
            &mut h,
            at(253402300799999 - n),
            key(at(u32::MAX as u64)),
            |_| Ok(()),
        )
        .unwrap();
    }
    let result = h.snapshot();
    assert!(result.to_string().len() <= 4096);
    assert_eq!(result["truncated"], true);
    assert_eq!(result["events"].as_array().unwrap().len(), 32);
    assert_eq!(result["events"][0]["atMs"], 253402300799998u64);
    assert_eq!(result["events"][31]["atMs"], 253402300799967u64);
}
