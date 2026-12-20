#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")"
test -s /usr/lib/librknnrt.so || { echo "Install Rockchip librknnrt.so 2.3.2 first" >&2; exit 1; }
if ! id wyoming-tts >/dev/null 2>&1; then
    useradd --system --home-dir /nonexistent --shell /usr/sbin/nologin wyoming-tts
fi
python3 -m venv venv
venv/bin/pip install --only-binary=:all: -r requirements.txt
mkdir -p models
verify() {
    if [[ ${#1} == 64 ]]; then
        echo "$1  $2" | sha256sum -c --status
    else
        [[ $(git hash-object "$2") == "$1" ]]
    fi
}
while read -r hash repo revision file; do
    path="models/$file"
    if [[ -f $path ]] && verify "$hash" "$path"; then continue; fi
    curl -fsSL --retry 4 --connect-timeout 15 --speed-limit 1024 --speed-time 60 \
        "https://huggingface.co/$repo/resolve/$revision/$file" -o "$path.part"
    verify "$hash" "$path.part" || { echo "Failed verification for $file" >&2; exit 1; }
    mv "$path.part" "$path"
    echo "Verified $file"
done <models.lst
