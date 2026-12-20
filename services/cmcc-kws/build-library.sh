#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
# Run in the install script's private build directory, with no network access.
set -eu
sources=/project/.cache/sources
code=/project/services/cmcc-kws
lib=${1:?staging library path}
prefix=aarch64-none-linux-gnu
sherpa=sherpa-onnx-2.0.4
ort=onnxruntime-linux-aarch64-glibc2_17-Release-1.28.2
unzip -q "$sources/sherpa-$ort.zip"
"$prefix-strip" --strip-unneeded "$ort/lib/libonnxruntime.so" -o "$lib/libonnxruntime.so"
tar xzf "$sources/$sherpa.tar.gz" "$sherpa/sherpa-onnx/c-api" "$sherpa/sherpa-onnx/csrc" "$sherpa/LICENSE"
for archive in kaldi-decoder-v0.6.5 kaldi-native-fbank-v1.23.3 kaldifst-v1.9.2 \
               openfst-v1.8.5-2026-11-21 eigen-5.0.1 json-v3.12.0; do
    dir=${archive%%-v[0-9]*}
    dir=${dir%%-[0-9]*}
    mkdir "$dir"
    tar xzf "$sources/sherpa-$archive.tar.gz" --strip-components=1 -C "$dir"
done
sdk=sherpa-onnx-v2.0.4-linux-aarch64-static-lib
set --
for name in sherpa-onnx-core kaldi-decoder-core kaldi-native-fbank-core kissfft-float ssentencepiece_core utf8proc; do
    set -- "$@" "$sdk/lib/lib$name.a"
done
tar xjf "$sources/$sdk.tar.bz2" "$@"

"$prefix-gcc" -std=c11 -Os -mcpu=cortex-a53 -fstack-protector-strong -fPIE \
    -Wall -Wextra -Werror -I"$sherpa" -c "$code/listen.c" -o listen.o
"$prefix-g++" -std=c++17 -DNDEBUG -Os -mcpu=cortex-a53 -fstack-protector-strong -fPIC \
    -ffunction-sections -fdata-sections -fvisibility-inlines-hidden \
    -I"$sherpa" -I"$ort/include" -Ijson/single_include -Ieigen -Iopenfst/src/include \
    -Ikaldi-decoder -Ikaldi-native-fbank -Ikaldifst -c "$sherpa/sherpa-onnx/c-api/c-api.cc" -o api.o

# Discard unused C API entry points *before* resolving the core archive. Otherwise
# the ASR and TTS objects pull in static initializers that survive final linking.
"$prefix-nm" -u listen.o | awk '$2 ~ /^SherpaOnnx/ {print $2}' | LC_ALL=C sort > required
awk '{print "-u", $1}' required > roots
"$prefix-ld" -r --gc-sections @roots api.o -o kws.o
printf '{ global: SherpaOnnx*; local: *; };\n' > exports.map
so=libsherpa-onnx-c-api.so
"$prefix-g++" -shared -Wl,--version-script=exports.map,-soname,"$so",-z,defs,--gc-sections,--exclude-libs,ALL \
    -Wl,-z,relro,-z,now,-z,max-page-size=4096 kws.o -Wl,--start-group "$@" -Wl,--end-group \
    -L"$lib" -lonnxruntime -lm -lpthread -ldl -s -o "$lib/$so"
"$prefix-nm" -D --defined-only "$lib/$so" | awk '{print $3}' | LC_ALL=C sort > exported
diff -u required exported
"$prefix-gcc" -pie listen.o -L"$lib" -Wl,-rpath-link,"$lib" \
    -Wl,-z,relro,-z,now,-z,max-page-size=4096 -s -lsherpa-onnx-c-api -o cmcc-kws
