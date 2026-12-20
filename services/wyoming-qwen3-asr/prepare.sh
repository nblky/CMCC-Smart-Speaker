#!/bin/bash
# Run as root in /opt/wyoming-qwen3-asr on the board.
set -euo pipefail
cd "$(dirname "$0")"
runtime='https://huggingface.co/qzxyz/qwen3asr_rk/resolve/800ff333bfef5033f765f11306e3f6258d519aae'
weights='https://huggingface.co/erquren/Qwen3-ASR-0.6B-RK/resolve/79ec437676452f759f1a67e5df5f8c54d218d744'
rockchip='https://raw.githubusercontent.com/airockchip/rknn-toolkit2/v2.3.2/rknpu2/runtime/Linux/librknn_api/aarch64'
verify() {
    if [[ ${#1} == 64 ]]; then
        echo "$1  $2" | sha256sum -c --status
    else
        [[ $(git hash-object "$2") == "$1" ]]
    fi
}
download() {
    local url=$1 hash=$2 dest=$3
    if [[ -f $dest ]] && verify "$hash" "$dest"; then return; fi
    mkdir -p "$(dirname "$dest")"
    curl -fLsS --retry 4 --connect-timeout 15 --speed-limit 2048 --speed-time 60 -o "$dest.part" "$url"
    verify "$hash" "$dest.part" || { echo "Invalid download: $dest" >&2; exit 1; }
    mv "$dest.part" "$dest"
}
python3 -m venv venv
venv/bin/pip install --only-binary=:all: -r requirements.txt
while read -r hash file; do download "$runtime/$file" "$hash" "qwen/$file"; done < runtime.lst
while read -r hash file; do download "$weights/$file" "$hash" "qwen/$file"; done < models.lst
if [[ ! -e /usr/lib/librknnrt.so ]]; then
    download "$rockchip/librknnrt.so" d31fc19c85b85f6091b2bd0f6af9d962d5264a4e410bfb536402ec92bac738e8 qwen/lib/librknnrt.so
    install -m 0644 qwen/lib/librknnrt.so /usr/lib/librknnrt.so
fi
# Give the original qwen3asr loader its expected paths and explicit input sizes.
mkdir -p active/encoder/rk3588
ln -sfn ../qwen/models/embd active/embd
ln -sfn ../qwen/models/tokenizer active/tokenizer
ln -sfn ../qwen/rk3588/rkllm active/rkllm
ln -sfn ../qwen/rk3588/preprocessor/mel_filters.npy active/mel_filters.npy
for s in 4 15; do
    ln -sfn "../../../qwen/rk3588/rknn/encoder-${s}s.fp16.rk3588.rknn" "active/encoder/rk3588/encoder_merged.fp16.${s}s.rk3588.rknn"
done
if ! id wyoming-asr >/dev/null 2>&1; then
    useradd --system --home-dir /nonexistent --shell /usr/sbin/nologin wyoming-asr
fi
venv/bin/python -B -m unittest -v
