#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
set -eu
cd "$(dirname "$0")/../app/webui"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -tags 's1services s1acoustics' -c -o "$tmp/room"
printf '%s\n' '#!/bin/sh' 'echo sweep >>/run/plays' >"$tmp/aplay"
chmod +x "$tmp/aplay"
docker run --rm --network none --platform linux/arm64 --tmpfs /run -v "$tmp:/fixture:ro" \
    -e S1_SYNTHETIC=1 cmcc-speaker-buildroot:local sh -ec '
    mkdir -p /run/cmcc-ha /run/cmcc-ha-data
    echo idle >/run/cmcc-ha-data/voice-state
    cp /fixture/room /usr/bin/linux-voice-assistant-cpp
    exec /usr/bin/linux-voice-assistant-cpp -test.v -test.run "^TestS1RoomSequence$"'
