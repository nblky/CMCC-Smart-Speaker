#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Create a compact, independently verifiable local S1 archive after acceptance."""
import argparse
import json
from pathlib import Path
import re
import shutil
import tempfile

from acceptance import digest
from check_release import evidence, verify
from usb import check

# Keep only inputs for S1, including the final resolved kernel configs. Exclude
# private development directories, host build caches and temporary guest images.
TREES = ('app/speaker-ui', 'app/webui', 'boards/cmcc-s1/speaker-os', 'boards/cmcc-s1/linux',
         'boards/cmcc-s1/rootfs-overlay', 'boards/cmcc-s1/recovery', 'boards/cmcc-s1/dvfs',
         'boards/common', 'configs', 'docs/s1-rust', 'package/cmcc-web', 'package/linux-voice-assistant-cpp',
         'services/cmcc-kws', 'services/cmcc-sserverd', 'tools')
FILES = ('Makefile', 'Config.in', 'external.mk', 'external.desc', 'README.md', 'docs/diagnostics.md',
         'docs/home-assistant.md', 'boards/cmcc-s1/firmware.mk', 'boards/cmcc-s1/make-images.py',
         'boards/cmcc-s1/README.md')
IGNORE = {'node_modules', 'target', '__pycache__', '.venv', '.git', '.DS_Store'}


def files(root):
    for path in sorted(root.iterdir()):
        if path.name in IGNORE or path.is_symlink():
            continue
        if path.is_dir():
            yield from files(path)
        elif path.is_file():
            yield path


def sources():
    paths = set(map(Path, FILES))
    for tree in TREES:
        paths.update(path for path in files(Path(tree)) if not any(part.startswith('.') for part in path.parts)
                     and path.suffix not in {'.key', '.pem', '.p12', '.log', '.bak', '.tmp'})
    for path in sorted(paths):
        check(path.is_file() and not path.is_symlink() and not any(c in str(path) for c in '\r\n'),
              f'invalid source path: {path}')
        yield path


def source_hashes():
    return ''.join(f'{digest(p)}  {p}\n' for p in sources())


def manifests(out, logs, originals):
    check(originals == source_hashes(), 'S1 sources changed during acceptance')
    (logs / 'tools.sha256').write_text(originals)
    (logs / 'preview.sha256').write_text(digest(out / 'preview.html') + '  preview.html\n')


def copy_file(root, folder, name):
    path = root / name
    check(not path.is_symlink() and path.is_file() and path.resolve().is_relative_to(root.resolve()),
          f'invalid archive input: {path}')
    destination = folder / name
    destination.parent.mkdir(parents=True, exist_ok=True)
    shutil.copy2(path, destination)


def archive(out):
    logs = evidence(out)
    record = json.loads((logs / 'results.json').read_text())
    match = re.fullmatch(r'[a-zA-Z0-9._+-]+-(s1rust\.[1-9][0-9]*)', record['candidate']['version'])
    check(match, 'expected S1 development version')
    dest = out / 'previous' / match[1]
    check(not dest.exists() and not dest.is_symlink(), f'archive already exists: {dest}')
    verify(out)
    for name in ('tools.sha256', 'preview.sha256'):
        check(name in record['logs'], 'acceptance must include source and preview hashes')
    check((logs / 'tools.sha256').read_text() == source_hashes(),
          'source files changed after acceptance')
    dest.parent.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=dest.parent) as scratch:
        stage = Path(scratch) / 'release'
        for path in sources():
            copy_file(Path.cwd(), stage / 'source', path)
        for tree in ('kernel', 'trial', 'rootfs', 'images', 'upgrade', 'kws', 'runtime'):
            for path in files(out / tree):
                copy_file(out, stage, path.relative_to(out))
        for name in ('ACCEPTANCE.md', 'report.json', 'preview.html', 'test/voice', 'virt/Image',
                     'virt/.config', 'virt/kernel.release', 'virt/mixer', 'virt/keys', 'virt/put',
                     'virt/pace.so', 'virt/peer', 'virt/bin/busybox', 'virt/ubiattach', 'virt/ubimkvol'):
            copy_file(out, stage, name)
        for path in files(out / 'virt/lib'):
            copy_file(out, stage, path.relative_to(out))
        for name in (*record['logs'], 'results.json'):
            copy_file(logs, stage / logs.relative_to(out), name)
        copy_file(out.parent / 'sserverd', stage, 'cmcc-sserverd')
        # Verify the copy before publishing it. Never merge into an old version.
        verify(stage, archive=True)
        check(not dest.exists() and not dest.is_symlink(), 'archive destination changed')
        stage.rename(dest)
    print('Archived', dest)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out', type=Path)
    try:
        archive(parser.parse_args().out)
    except (KeyError, OSError, ValueError) as exc:
        parser.exit(1, f'S1 archive stopped: {exc}\n')
