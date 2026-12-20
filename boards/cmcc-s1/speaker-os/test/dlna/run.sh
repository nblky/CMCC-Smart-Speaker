#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
# Host-only. Build the current renderer's output module against its target libs.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -f "$work/tone.mp3"; rmdir "$work"' EXIT
ffmpeg -loglevel error -f lavfi -i 'sine=frequency=440:duration=22:sample_rate=44100' \
    -codec:a libmp3lame -b:a 192k -ac 2 "$work/tone.mp3"
docker run --rm --platform linux/arm64 --network none \
    -v "${SOS_VOLUME:-cmcc-speaker-os-s1}:/build:ro" -v "$here:/test:ro" \
    -v "$work:/input:ro" -i "${BUILDER:-cmcc-speaker-buildroot:local}" sh -es <<'SCRIPT'
mkdir -p /check/usr /check/etc /check/dev /check/tmp
cd /build/cmcc-s1/build/cmcc-dlna-*/src
make -s -f - bench <<'EOF'
include Makefile
bench:
	$(CC) -I. -I.. $(DEFS) $(CFLAGS) $(AM_CPPFLAGS) /test/bench.c logging.o song-meta-data.o xmldoc.o xmlescape.o $(gmediarender_LDADD) $(LIBS) -o /check/bench
EOF
cd /build/cmcc-s1/target
grep -q 'export CMCC_DLNA_EARLY_BUFFER=1' opt/cmcc-dlna/service
grep -q -- '--gstout-buffer-duration=5.0' opt/cmcc-dlna/service
cp -a lib /check/
cp -a usr/lib usr/share /check/usr/
touch /check/dev/null
export GST_PLUGIN_SYSTEM_PATH=/usr/lib/gstreamer-1.0 GST_REGISTRY_FORK=no XDG_CACHE_HOME=/tmp HOME=/tmp
python3 -u /test/bench.py
SCRIPT
