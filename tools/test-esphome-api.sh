#!/bin/sh
# Run the shared protocol tests on an ARM64 Docker host with the S1 Buildroot SDK.
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
upstream=${1:?usage: sh tools/test-esphome-api.sh /path/to/voice-music-assistant}
pkg=buildroot/package/thirdreality/linux-voice-assistant-cpp
pin=$(awk '$1 == "LINUX_VOICE_ASSISTANT_CPP_VERSION" {print $3}' "$root/package/linux-voice-assistant-cpp/linux-voice-assistant-cpp.mk")
test "$(git -C "$upstream" rev-parse HEAD)" = "$pin" || { echo "Expected upstream $pin" >&2; exit 1; }
docker volume inspect cmcc-speaker-s1-arm64 >/dev/null
docker run --rm -i --network none --platform linux/arm64 \
    -v cmcc-speaker-s1-arm64:/build:ro -v "$(cd "$upstream" && pwd)/$pkg:/upstream:ro" \
    -v "$root/package/linux-voice-assistant-cpp:/patches:ro" \
    -v "$root/tools/test-esphome-api.cpp:/test.cpp:ro" \
    cmcc-speaker-buildroot:local bash -es -- "$pkg" <<'CHECK'
cd /tmp
mkdir -p "$1"
cp -r /upstream/. "$1/"
for patchfile in /patches/*.patch; do patch -s --batch -p1 < "$patchfile"; done
cd "$1"
export PATH=/build/cmcc-s1/host/bin:$PATH
sysroot=$(aarch64-none-linux-gnu-g++ -print-sysroot)
protoc -Iproto --cpp_out=. proto/api_options.proto proto/api.proto
aarch64-none-linux-gnu-g++ -std=c++20 -Wno-deprecated-declarations -Isrc -I. \
    -ffunction-sections -fdata-sections -Wl,--gc-sections -pthread \
    /test.cpp api{,_options}.pb.cc src/protocol/{Frame,MessageRegistry,Connection,ApiServer}.cpp \
    src/state/{ServerState_Notify,PreferencesWriter}.cpp src/util/Log.cpp \
    src/tr/{TimeSync,TimeZoneSync,NetworkPolicy}.cpp $(pkg-config --cflags --libs protobuf) -o /tmp/protocol-test
"$sysroot/lib/ld-linux-aarch64.so.1" --library-path "$sysroot/lib:$sysroot/usr/lib" /tmp/protocol-test
CHECK
