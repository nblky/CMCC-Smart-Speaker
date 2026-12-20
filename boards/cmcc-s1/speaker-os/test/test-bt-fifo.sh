#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
# Run inside the ARM64 Buildroot container after building the S1 target.
set -eu
testdir=$(cd "$(dirname "$0")" && pwd)
out=/build/cmcc-s1
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$out/build/bluez-alsa-4.3.1/src"
"$out/host/bin/aarch64-none-linux-gnu-gcc" -DHAVE_CONFIG_H -I. -I.. \
    -I"$out/staging/usr/include/glib-2.0" -I"$out/staging/usr/lib/glib-2.0/include" \
    "$testdir/bt_fifo.c" io.o audio.o -Wl,--wrap=poll -lpthread -lm -lglib-2.0 -o "$tmp/test"
"$out/target/lib/ld-linux-aarch64.so.1" --library-path "$out/target/lib:$out/target/usr/lib" "$tmp/test"
"$out/host/bin/aarch64-none-linux-gnu-gcc" -std=c11 -Os -Wall -Wextra -Werror \
    -I../utils/aplay "$testdir/bt_playout.c" -Wl,--wrap=poll,--wrap=clock_gettime -o "$tmp/playout"
"$out/target/lib/ld-linux-aarch64.so.1" --library-path "$out/target/lib:$out/target/usr/lib" "$tmp/playout"

# Keep the probe out of the target. Check the real ioctl against a live
# anonymous pipe and verify that all data is still there after sampling.
"$out/host/bin/aarch64-none-linux-gnu-gcc" -std=c11 -Os -Wall -Wextra -Werror \
    '-DUART_STATS="uart"' "$testdir/bt_watch.c" -o "$tmp/bt-watch"
cd "$tmp"
python3 - "$out/target" <<'PY'
import fcntl, os, pathlib, subprocess, sys

root = sys.argv[1]
cmd = [root + "/lib/ld-linux-aarch64.so.1", "--library-path",
       root + "/lib:" + root + "/usr/lib", "./bt-watch"]
uart = pathlib.Path("uart")
uart.write_text("serinfo:\n0: console tx:1 rx:2\n6: radio tx:31 rx:456 fe:2\n")
r, w = os.pipe()
path = f"/proc/{os.getpid()}/fd/{r}"
capacity = fcntl.fcntl(r, fcntl.F_GETPIPE_SZ)
data = bytes(range(256)) * 16
assert os.write(w, data) == len(data)
rows = subprocess.check_output(cmd + [path, "3"], text=True, timeout=3).splitlines()
assert len(rows) == 3
for row in rows:
    fields = row.split()
    assert fields[0] == "@" and list(map(int, fields[2:6])) == [31, 456, len(data), capacity]
assert os.read(r, len(data)) == data
uart.write_text("serinfo:\n6: missing\n7: other tx:1 rx:2\n")
for args, expected in [([path, "1"], 3), ([path, "30001"], 1), (["uart", "1"], 1)]:
    assert subprocess.run(cmd + args, capture_output=True, timeout=3).returncode == expected
print("PASS S1 BT watch: UART6 only, non-consuming FIFO, bounded samples")
PY
