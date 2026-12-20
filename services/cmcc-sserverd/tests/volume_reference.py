#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Compare the S1 reference curve to cmcc-web without touching the Go tree."""
import argparse
import difflib
import json
import os
from pathlib import Path
import subprocess
import tempfile


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--write', action='store_true', help='regenerate the checked-in CSV')
    args = parser.parse_args()
    tests = Path(__file__).resolve().parent
    webui = tests.parents[2] / 'app/webui'
    fixture = tests / 'fixtures/s1-volume.csv'
    with tempfile.TemporaryDirectory() as tmp:
        overlay = Path(tmp) / 'overlay.json'
        output = Path(tmp) / 'volume.csv'
        overlay.write_text(json.dumps({'Replace': {
            str(webui / 's1_volume_reference_test.go'): str(tests / 'fixtures/volume_test.go'),
        }}), encoding='utf-8')
        subprocess.run(['go', 'test', '-overlay', str(overlay), '-count=1',
                        '-run', '^TestExportS1VolumeReference$', '.'], cwd=webui,
                       env={**os.environ, 'S1_VOLUME_REFERENCE': str(output)}, check=True)
        actual = output.read_bytes()
    if args.write:
        fixture.write_bytes(actual)
    expected = fixture.read_bytes()
    if expected != actual:
        diff = difflib.unified_diff(expected.decode().splitlines(True), actual.decode().splitlines(True),
                                    fromfile=fixture.name, tofile='cmcc-web')
        raise SystemExit(''.join(diff))
    print('S1 volume reference matches cmcc-web at all 101 levels')


if __name__ == '__main__':
    main()
