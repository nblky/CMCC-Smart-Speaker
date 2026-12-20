# SPDX-License-Identifier: GPL-2.0-only
"""Recompute S1 size and process budgets from the same files and guest logs."""
import re


def socket_times(text, total):
    lines = [line for line in text.splitlines() if line.startswith('S1-OS ALSA socket us:')]
    if len(lines) != 1 or not re.fullmatch(r'S1-OS ALSA socket us:( [1-9][0-9]*){101}', lines[0]):
        raise ValueError('expected 101 per-level socket times')
    times = sorted(map(int, lines[0].split(':')[1].split()))
    if sum(times) != total:
        raise ValueError('socket samples do not add up to the sweep total')
    return times


def mixer_samples(text, total):
    times = socket_times(text, total)
    # Nearest-rank percentiles. No interpolation or discarded startup sample.
    return {'p50Us': times[50], 'p95Us': times[95], 'maxUs': times[-1]}


def rust_sample(text):
    matches = re.findall(r'^S1-OS cmcc-sserverd Pss: (\d+) kB VmRSS:\s*(\d+) kB RssAnon:\s*(\d+) kB Threads:\s*(\d+) *$', text, re.M)
    if len(matches) != 1:
        raise ValueError('expected exactly one Rust process sample')
    pss, rss, anon, threads = map(int, matches[0])
    if not (0 < pss <= rss and 0 < anon <= rss and pss <= 2048 and threads == 2):
        raise ValueError('invalid Rust memory or thread count, or PSS exceeds 2 MiB')
    return {'pssKiB': pss, 'rssKiB': rss, 'anonKiB': anon, 'threads': threads}


def rust_binary(out, archive):
    return out / 'cmcc-sserverd' if archive else out.parent / 'sserverd/cmcc-sserverd'


def resources(out, logs, record, *, archive=False):
    # check_assets separately verifies the binary against the guest hashes.
    rust = rust_binary(out, archive).stat().st_size
    if not 0 < rust <= 1 << 20:
        raise ValueError('S1 Rust binary exceeds 1 MiB or is empty')
    result = {'rustBytes': rust, 'boots': {}}
    for name, total in record['mixerSweepUs'].items():
        text = (logs / f'{name}.log').read_text(errors='replace')
        sample = rust_sample(text)
        if sample['pssKiB'] != record['memoryKiB'][name]['cmcc-sserverd']:
            raise ValueError(f'Rust memory sample differs in {name}')
        result['boots'][name] = {**sample, **mixer_samples(text, total)}
    return result
