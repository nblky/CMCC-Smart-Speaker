#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
set -eu
root=${1:?output staging tree}
source_dir=/project/.cache/sources
code=/project/services/cmcc-kws
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export PATH=/build/toolchain/bin:$PATH
lib=$root/usr/lib
data=$root/usr/share/cmcc-kws
mkdir -p "$lib" "$data" "$root/usr/bin"
(cd "$work" && sh "$code/build-library.sh" "$lib")
install -m755 "$work/cmcc-kws" "$root/usr/bin/"
ort=$work/onnxruntime-linux-aarch64-glibc2_17-Release-1.28.2
model=sherpa-onnx-kws-zipformer-zh-en-3M-2025-12-20
tar xjf "$source_dir/$model.tar.bz2" -C "$work" --strip-components=1 \
    "$model/tokens.txt" "$model/encoder-epoch-13-avg-2-chunk-8-left-64.int8.onnx" \
    "$model/decoder-epoch-13-avg-2-chunk-8-left-64.onnx" "$model/joiner-epoch-13-avg-2-chunk-8-left-64.int8.onnx"
(cd "$work" && sha256sum -c "$code/model-inputs.sha256")
# Prepare the ORT graph once on the ARM64 builder with the exact target runtime.
# This converter, its headers and the unoptimized ONNX files stay off the device.
gcc -std=c11 -Os -Wall -Wextra -Werror -I"$ort/include" "$code/convert.c" -L"$lib" -lonnxruntime -o "$work/convert"
rm -f "$data/encoder.int8.onnx" "$data/decoder.onnx" "$data/joiner.int8.onnx"
for stage in encoder decoder joiner; do
    suffix=.int8
    if [ "$stage" = decoder ]; then suffix=; fi
    LD_LIBRARY_PATH="$lib" "$work/convert" "$work/$stage-epoch-13-avg-2-chunk-8-left-64$suffix.onnx" \
        "$work/$stage$suffix.ort"
    install -m644 "$work/$stage$suffix.ort" "$data/"
done
install -m644 "$work/tokens.txt" "$code/keywords.txt" "$code/cpu.conf" "$data/"
notices=$root/usr/share/licenses/cmcc-kws
mkdir -p "$notices"
install -m644 "$work/sherpa-onnx-2.0.4/LICENSE" "$notices/sherpa-onnx-v2.0.4-LICENSE"
install -m644 "$ort/LICENSE" "$notices/sherpa-ort-1.28.2-LICENSE"
install -m644 "$ort/ThirdPartyNotices.txt" "$notices/sherpa-ort-1.28.2-ThirdPartyNotices.txt"
install -m644 "$code/MODEL-NOTICE" "$code/model-inputs.sha256" "$notices/"
# Keep the source notices with the reduced shared library, without duplicate license files.
(
    cd "$work"
    printf 'kaldi-decoder 0.6.5 and kaldi-native-fbank 1.23.3 share sherpa-onnx-v2.0.4-LICENSE.\n'
    cmp kaldi-decoder/LICENSE sherpa-onnx-2.0.4/LICENSE
    cmp kaldi-native-fbank/LICENSE sherpa-onnx-2.0.4/LICENSE
    for file in kaldifst/LICENSE openfst/COPYING json/LICENSE.MIT eigen/COPYING.* \
                "$source_dir"/sherpa-kissfft-LICENSE "$source_dir"/sherpa-kissfft-BSD \
                "$source_dir"/sherpa-utf8proc-LICENSE "$source_dir"/sherpa-simple-sentencepiece-LICENSE; do
        printf '\n--- %s ---\n' "${file#"$source_dir"/}"
        cat "$file"
    done
) > "$notices/sherpa-dependencies.txt"
