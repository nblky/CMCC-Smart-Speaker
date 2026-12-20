# SPDX-License-Identifier: GPL-2.0-only
"""Validate UBI counts by attachment. The device number changes in Recovery."""
import json
import re
from usb import check

LOGS = {'nand-bad-data.log', 'install-bad-data.log'}


def volumes(text, *, simulation=False):
    # There may be several mounts but exactly one UBI attachment per partition.
    result = {}
    for name, mib, number in (('system', 98, 5), ('data', 107, 6)):
        label = 'NAND simulator partition ' + str(number) if simulation else name
        matches = re.findall(rf'\bubi(\d+): attached mtd(\d+) \(name "{label}", size {mib} MiB\)', text)
        check(len(matches) == 1, f'missing or ambiguous {name} attachment')
        index, mtd = matches[0]
        check((not simulation or int(mtd) == number) and all(v['ubi'] != int(index) and v['mtd'] != int(mtd)
              for v in result.values()), 'duplicate or wrong UBI device')
        counts = re.findall(rf'\bubi{index}: good PEBs: (\d+), bad PEBs: (\d+), corrupted PEBs: (\d+)', text)
        check(len(counts) == 1, f'missing or ambiguous {name} PEB counts')
        good, bad, corrupt = map(int, counts[0])
        check(good + bad == mib * 8 and corrupt <= good, f'wrong {name} PEB total')
        result[name] = dict(mtd=int(mtd), ubi=int(index), good=good, bad=bad, corrupted=corrupt)
    return result


def verify_bad_data(text, mode):
    check(mode in ('nand', 'install') and f'cmcc_test={mode} ' in text and
          'nandsim.badblocks=1192,1600' in text and text.splitlines().count('CMCC_S1_OS_OK') == 1 and
          'S1-OS verified 256 MiB disposable NAND and S1 partition geometry' in text and
          'Kernel panic' not in text and 'oom-kill:' not in text, 'wrong simulated NAND guest')
    result = volumes(text, simulation=True)
    check(result['system']['bad'] == 0 and result['data']['bad'] == 2 and
          not any(v['corrupted'] for v in result.values()), 'wrong bad PEB simulation')
    if mode == 'install':
        for part in ('mismatched confirmation refused', 'simulated boot write failure retained package',
                     'boot and system read back, misc cleared, settings retained'):
            check(text.count(part) == 1, 'incomplete simulated bad PEB installation')
    return result


def summarize(logs, record):
    from acceptance import boot_evidence, guest
    nand = logs / 'nand-bad-data.log'
    install = logs / 'install-bad-data.log'
    candidate = record['candidate']
    boot = guest(nand, 'nand', candidate)
    recovery = guest(install, 'install', candidate)
    volumes = verify_bad_data(boot, 'nand')
    verify_bad_data(recovery, 'install')
    _, hashes, rust = boot_evidence(nand, 'nand', candidate)
    check(hashes == record['installed'] and rust == record['rust'] and
          f"installed {candidate['version']}, boot and system read back" in recovery, 'bad PEB firmware differs')
    replies = re.findall(r'^S1-GUEST-API firmware-status (.+)$', boot, re.M)
    check(len(replies) == 1, 'missing simulated firmware status')
    free = json.loads(replies[0])['upgrade']['stageFreeBytes']
    minimum = record['minimumStageBytes']
    check(minimum <= free <= 107 << 20 and
          f'minimumStageBytes={minimum} actualStageFreeBytes={free} stageSpaceReady=true' in boot,
          'bad PEB df and API disagree')
    return dict(volumes=volumes, simulatedFreeBytes=free)
