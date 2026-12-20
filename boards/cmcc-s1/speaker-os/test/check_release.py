#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Recheck the local S1 release against the last successful offline acceptance."""
import argparse
import json
from pathlib import Path
import re
import sys

from acceptance import (BOOTS, IMAGES, PACKAGE, VARIANTS, boot_evidence, check_assets,
                        digest, manifest, mic_evidence, mixer_evidence, mute_evidence, runtime_files, stream_evidence, verify_inputs)
from usb import check
from resources import resources
from mixer_bench import measurements
from web_bench import web_measurements
from kws_background import compare as compare_background, compare_graphs, compare_runtime
import peer
import kernel_pair
import nand_health
import ram_pair
import service_cold
import service_trial


def evidence(out):
    # A later failed or unfinished run may have a newer directory. Follow only
    # the successful report's link, without accepting arbitrary paths from it.
    links = re.findall(r'\(evidence/(\d{8}T\d{6}Z)/results\.json\)', (out / 'ACCEPTANCE.md').read_text())
    check(len(links) == 1, 'expected a unique evidence link in ACCEPTANCE.md')
    return out / 'evidence' / links[0]


def verify_logs(logs, hashes):
    required = {'images.log', 'trial-image.log', 'target.log', 'voice.log', 'ui.log', 'trial-224m.log',
                *(mode + '.log' for mode in BOOTS),
                *(mode + suffix + '.log' for mode in ('recovery', 'install') for suffix in VARIANTS)}
    check(required <= hashes.keys(), 'incomplete evidence')
    for name, sha in hashes.items():
        check(Path(name).name == name and name not in ('', '..', 'results.json'), 'invalid evidence name')
        path = logs / name
        check(not path.is_symlink() and path.is_file() and digest(path) == sha, f'changed evidence: {name}')


def verify_archive_files(out, logs, hashes):
    # Explicit archive mode must never pick up a later build from the workspace.
    # Verify paths relative to the archived source tree, including symlink targets.
    checked = 0
    for manifest_name, root in [('tools.sha256', out / 'source'), ('preview.sha256', out)]:
        check(manifest_name in hashes, f'missing archive manifest: {manifest_name}')
        root = root.resolve(strict=True)
        seen = set()
        for row in (logs / manifest_name).read_text().splitlines():
            entry = re.fullmatch(r'([0-9a-f]{64})  (.+)', row)
            check(entry, f'invalid archive entry in {manifest_name}')
            sha, name = entry.groups()
            relative = Path(name)
            check(not relative.is_absolute() and '..' not in relative.parts and relative not in seen,
                  f'invalid archive path: {name}')
            if manifest_name == 'preview.sha256':
                check(name == 'preview.html', 'unexpected preview path')
            path = (root / relative).resolve(strict=True)
            check(path.is_relative_to(root) and path.is_file() and digest(path) == sha,
                  f'changed archive file: {name}')
            seen.add(relative)
        check(seen, f'empty archive manifest: {manifest_name}')
        checked += len(seen)
    return checked


def verify(out, *, archive=False):
    logs = evidence(out)
    record = json.loads((logs / 'results.json').read_text())
    hashes = record['sha256']
    inputs = (*IMAGES, 'virt/Image', 'rootfs/rootfs.cpio.xz', 'trial/rootfs.cpio.xz',
              'kernel/.config', 'trial/kernel/.config', 'rootfs/.config')
    if 'virt/.config' in hashes or 'kernel-profiles.log' in record['logs'] or 'kernelPair' in record:
        check('kernel-profiles.log' in record['logs'] and 'virt/.config' in hashes, 'missing kernel profile evidence')
        inputs += ('virt/.config',)
    for name in inputs:
        check(digest(out / name) == hashes[name], f'{name} has changed since acceptance')
    package = manifest(out / PACKAGE)
    check(package == record['candidate'], 'web package version mismatch')
    verify_inputs(out, package, hashes)
    verify_logs(logs, record['logs'])
    for name in (*BOOTS, 'trial-224m'):
        path = logs / f'{name}.log'
        mode = 'trial' if name == 'trial-224m' else name
        memory, installed, rust = boot_evidence(path, mode, package)
        check((installed, memory, rust) == (record['installed'], record['memoryKiB'][name], record['rust']),
              f'{name} guest does not match report')
        text = path.read_text(errors='replace')
        check(mixer_evidence(text, mode) == record['mixerSweepUs'][name], f'{name} mixer mismatch')
        check(mute_evidence(text, name) == record['muteMemory'][name], f'{name} mute mismatch')
    check_assets(out, record['installed'], archive=archive, version=package['version'])
    check(record['resources'] == resources(out, logs, record, archive=archive), 'resource checks differ')
    if archive:
        count = verify_archive_files(out, logs, record['logs'])
        print(f'Checked {count} archived source and preview files')
    if 'trialMic' in record or 'trial-mic.log' in record['logs']:
        check('trial-mic.log' in record['logs'] and record['trialMic'] == mic_evidence(logs, record),
              'microphone cycle evidence differs')
    if 'trialWatch' in record or 'trial-watch.log' in record['logs']:
        check('trial-watch.log' in record['logs'] and record['trialWatch'] == mic_evidence(logs, record, watch=True),
              'capture and KWS progress differs')
    if 'peers' in record or peer.LOGS.intersection(record['logs']):
        check(peer.LOGS <= record['logs'].keys() and record.get('peers') == peer.summarize(logs, record),
              'protocol peer evidence differs')
    for name, values in record.get('streams', {}).items():
        check(name in record['logs'] and (name == 'voice.log' or name == f"stream-{values['positives']}.log"),
              'invalid stream evidence path')
        check(values == stream_evidence((logs / name).read_text(), values['positives']), 'stream replay differs')
    if 'serviceTrial' in record or service_trial.LOGS.intersection(record['logs']):
        check(service_trial.LOGS <= record['logs'].keys() and
              record.get('serviceTrial') == service_trial.evidence(logs, record), 'service trial differs')
    if 'serviceCold' in record or service_cold.LOGS.intersection(record['logs']):
        check(service_cold.LOGS <= record['logs'].keys() and 'serviceTrial' in record and
              record.get('serviceCold') == service_cold.summarize(logs, record), 'cold boot results differ')
    if 'ramPair' in record or 'ram-prior.json' in record['logs']:
        required = {'ram-prior.json', *(f'pair-ram-{label}-{n}.log' for label in ram_pair.LABELS for n in (1, 2, 3))}
        check(required <= record['logs'].keys() and record['ramPair'] == ram_pair.summarize(logs, record),
              'RAM comparison differs')
    if 'ramSteady' in record or ram_pair.STEADY_LOGS.intersection(record['logs']):
        check(ram_pair.STEADY_LOGS <= record['logs'].keys() and 'ramPair' in record and
              record.get('ramSteady') == ram_pair.steady_summary(logs, record), 'steady RAM comparison differs')
    if 'kernelPair' in record or kernel_pair.LOGS.intersection(record['logs']):
        check(kernel_pair.LOGS <= record['logs'].keys() and
              record.get('kernelPair') == kernel_pair.summarize(out, logs, record), 'kernel comparison differs')
    if 'badData' in record or nand_health.LOGS.intersection(record['logs']):
        check(nand_health.LOGS <= record['logs'].keys() and
              record.get('badData') == nand_health.summarize(logs, record), 'bad data PEB evidence differs')
    pair = ('kws-background-previous.log', 'kws-background-current.log')
    if 'kwsBackground' in record or any(name in record['logs'] for name in pair):
        check(all(name in record['logs'] for name in pair), 'missing background replay evidence')
        check(record['kwsBackground'] == compare_background(*(logs.joinpath(name).read_text() for name in pair),
                                                           record['installed']), 'KWS background replay differs')
    pair = ('graphs-previous.log', 'graphs-current.log')
    if 'modelReplay' in record or any(name in record['logs'] for name in pair):
        check(all(name in record['logs'] for name in pair) and 'ramPair' in record and
              record.get('modelReplay') == compare_graphs(logs, record['installed']), 'model replay differs')
    pair = ('ort-reference.log', 'ort-candidate.log')
    if 'ortComparison' in record or any(name in record['logs'] for name in pair):
        check(all(name in record['logs'] for name in pair), 'missing ORT replay evidence')
        observed = compare_runtime(*(logs.joinpath(name).read_text() for name in pair), record['installed'])
        check(record.get('ortComparison') == observed and observed['current']['runtimeBytes'] ==
              (out / 'kws/usr/lib/libonnxruntime.so').stat().st_size, 'ORT runtime comparison differs')
        check(record.get('runtimeFiles') == runtime_files(out, record['installed']), 'ORT manifest differs')
        for name, copy in [('operators.config', 'runtime-operators.config'), ('SHA256SUMS', 'runtime.sha256')]:
            check(record['logs'].get(copy) == digest(out / 'runtime' / name), f'changed ORT input: {name}')
    if 'mixerBench' in record or 'mixer-bench.log' in record['logs']:
        check('mixer-bench.log' in record['logs'], 'missing mixer benchmark log')
        check(record['mixerBench'] == measurements((logs / 'mixer-bench.log').read_text(errors='replace'),
                                                  record['installed']['/usr/bin/cmcc-sserverd'], package['kernel']),
              'mixer benchmark differs')
    if 'webBench' in record or 'web-bench.log' in record['logs']:
        check('web-bench.log' in record['logs'], 'missing web benchmark log')
        check(record['webBench'] == web_measurements((logs / 'web-bench.log').read_text(errors='replace'),
                                                     record['installed'], package), 'web benchmark differs')
    print(f"Verified {package['version']} against {logs.name}: {len(inputs)} local inputs, "
          f"{len(record['installed'])} guest files, {len(record['logs'])} evidence files")


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out', type=Path)
    parser.add_argument('--archive', action='store_true', help='use only archived assets and verify source manifests')
    args = parser.parse_args()
    try:
        verify(args.out, archive=args.archive)
    except (OSError, KeyError, TypeError, ValueError) as error:
        sys.exit(f'S1 release check failed: {error}')
