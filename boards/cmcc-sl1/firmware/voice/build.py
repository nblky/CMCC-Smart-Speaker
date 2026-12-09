"""Build the local SL1 voice rootfs overlay from extracted firmware and an IVW model."""
import argparse
import hashlib
import json
from pathlib import Path
import shutil
import subprocess

p = argparse.ArgumentParser(description=__doc__)
p.add_argument("rootfs", type=Path, help="extracted SL1 factory root filesystem")
p.add_argument("userdata", type=Path, help="directory containing dingdong/vbox")
p.add_argument("mini2_ivw", type=Path, nargs="?", help="optional Mini2 factory IVW directory for comparison")
p.add_argument("overlay", type=Path, help="new rootfs overlay directory")
p.add_argument("--zig", default="zig")
p.add_argument("--speex-prefix", type=Path, required=True,
               help="ARM64 SpeexDSP installation containing include/ and lib/libspeexdsp.a")
p.add_argument("--sherpa-kit", type=Path,
               help="optional Sherpa keyword kit with lib/, model/, and licenses/")
p.add_argument("--sherpa-include", type=Path,
               help="directory containing sherpa-onnx/c-api/c-api.h for the kit")
args = p.parse_args()
if bool(args.sherpa_kit) != bool(args.sherpa_include):
    p.error("--sherpa-kit and --sherpa-include must be supplied together")
here = Path(__file__).resolve().parent
def factory_resource(directory, nickname):
    config = json.loads((directory / "config.json").read_text())
    record, = (item for item in config["reslist"] if item["nickname"] == nickname)
    name = record["resname"]
    if Path(name).name != name:
        raise ValueError("invalid IVW resource filename")
    resource = directory / name
    data = resource.read_bytes()
    if hashlib.md5(data).hexdigest() != record["filemd5"].lower():
        raise ValueError(f"Factory IVW checksum mismatch in {directory}")
    return resource, {"nickname": nickname, "version": config["version"],
                      "sha256": hashlib.sha256(data).hexdigest(), "bytes": len(data)}


sources = [(args.userdata / "dingdong/vbox/ivw", "晓言", "sl1")]
if args.mini2_ivw:
    sources.append((args.mini2_ivw, "叮咚", "mini2"))
resources = [(factory_resource(folder, word), machine) for folder, word, machine in sources]
base = args.overlay / "opt/sl1-voice"
base.mkdir(parents=True, exist_ok=False)
for sub in ("bin", "lib", "sounds"):
    (base / sub).mkdir()
for name in ("ld-linux-aarch64.so.1", "libc.so.6", "libm.so.6", "libdl.so.2",
             "libpthread.so.0", "librt.so.1", "libgcc_s.so.1", "libstdc++.so.6",
             "libasound.so.2", "libcae.so", "libIvw60.so", "libcurl.so.4",
             "libssl.so.1.1", "libcrypto.so.1.1", "libz.so.1"):
    src = next((d / name for d in (args.rootfs / "lib64", args.rootfs / "usr/lib64")
                if (d / name).is_file()), None)
    if src is None:
        raise FileNotFoundError(name)
    shutil.copyfile(src, base / "lib" / name)
    (base / "lib" / name).chmod(0o755)
for name in ("aplay", "amixer"):
    shutil.copyfile(args.rootfs / "usr/bin" / name, base / "bin" / name)
    (base / "bin" / name).chmod(0o755)
(base / "bin/arecord").symlink_to("aplay")
ring = args.userdata / "dingdong/vbox/ring"
items = {x["ringkey"]: x["ringfilename"] for x in json.loads((ring / "ringconfig.json").read_text())["ringitem"]}
for event in ("startup_ring", "adjust_volume", "go_to_sleep_hand_1", "cancel_sleep", "wakeup_response_1"):
    source = ring / "woman" / items[event]
    # Trim the loud factory voice and the short key tone before encoding PCM.
    trim = {"startup_ring": -9, "go_to_sleep_hand_1": -16, "cancel_sleep": -9, "adjust_volume": -11}.get(event, 0)
    subprocess.run(["ffmpeg", "-nostdin", "-loglevel", "error", "-i", str(source),
                    "-af", f"volume={trim}dB", "-ac", "2",
                    "-ar", "44100", "-c:a", "pcm_s16le", str(base / "sounds" / (event + ".wav"))], check=True)
# Stream this short cue through one open PCM while the keys are active.
subprocess.run(["ffmpeg", "-nostdin", "-loglevel", "error", "-i", str(base / "sounds/adjust_volume.wav"),
                "-f", "s16le", str(base / "sounds/adjust_volume.s16")], check=True)
(base / "ivw").mkdir()
manifest = {}
for (resource, meta), machine in resources:
    shutil.copyfile(resource, base / "ivw" / (machine + ".jet"))
    manifest[machine] = meta
(base / "ivw/manifest.json").write_text(json.dumps(manifest, indent=2, ensure_ascii=False) + "\n")

for source in ("sl1-cae", "sl1-spatial", "sl1-panel", "sl1-aec", "sl1-keytone"):
    deps = (["-I", str(args.speex_prefix / "include"), str(args.speex_prefix / "lib/libspeexdsp.a")]
            if source == "sl1-aec" else [])
    subprocess.run([args.zig, "cc", "-std=gnu11", "-target", "aarch64-linux-gnu.2.24",
                    "-Wall", "-Wextra", "-Wno-unused-parameter", "-Werror", "-O2", "-s",
                    str(here / (source + ".c")), *deps, "-lm", "-ldl", "-o", str(base / "bin" / source)], check=True)
for name in ("start", "play-pause", "voice-input", "acoustics", "asound.conf", "SpeexDSP-COPYING"):
    shutil.copy2(here / name, base / name)

if args.sherpa_kit:
    wake = base / "wake"
    (wake / "lib").mkdir(parents=True)
    (wake / "model").mkdir()
    for name in ("libsherpa-onnx-c-api.so", "libonnxruntime.so"):
        shutil.copy2(args.sherpa_kit / "lib" / name, wake / "lib" / name)
    for name in ("encoder.int8.onnx", "decoder.onnx", "joiner.int8.onnx", "tokens.txt"):
        shutil.copy2(args.sherpa_kit / "model" / name, wake / "model" / name)
    shutil.copytree(args.sherpa_kit / "licenses", wake / "licenses")
    shutil.copy2(here / "wake-keywords.txt", wake / "model" / "keywords.txt")
    shutil.copy2(here / "kws-cpu.conf", wake / "cpu.conf")
    subprocess.run([args.zig, "cc", "-std=c11", "-target", "aarch64-linux-gnu.2.24",
                    "-Wall", "-Wextra", "-Werror", "-O2", "-s",
                    "-I", str(args.sherpa_include), str(here / "sl1-kws.c"),
                    "-L", str(wake / "lib"), "-lsherpa-onnx-c-api",
                    "-o", str(wake / "sl1-kws")], check=True)
