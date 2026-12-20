#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
# Build the private ORT-format CPU runtime on Linux ARM64. Inputs are mounted
# read-only. Keep the full ONNX loader on the host for model conversion.
set -eu
sources=/project/.cache/sources
code=/project/services/cmcc-kws
export LC_ALL=C
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
mkdir ort python mirror build
tar -xzf "$sources/ort-onnxruntime-1.28.2.tar.gz" -C ort --strip-components=1 \
    --exclude='onnxruntime-*/onnxruntime/test/*' --exclude='onnxruntime-*/java/*' \
    --exclude='onnxruntime-*/js/*' --exclude='onnxruntime-*/csharp/*' --exclude='onnxruntime-*/winml/*'
while read -r hash name url; do
    case "$name" in
        ort-*.zip)
            target="$work/mirror/${url#https://}"
            mkdir -p "$(dirname "$target")"
            ln -s "$sources/$name" "$target" ;;
    esac
done < "$code/runtime.lock"
unzip -q "$sources/ort-flatbuffers.zip" '*/python/flatbuffers/*' -d python
export PYTHONPATH="$work/python/flatbuffers-23.5.26/python:$work/ort/tools/python:$work/ort/tools/ci_build"
python3 - <<'PY'
from pathlib import Path
from util.ort_format_model import create_config_from_models
from reduce_op_kernels import reduce_ops

models = sorted(Path('/models').glob('*.ort'))
if [m.name for m in models] != ['decoder.ort', 'encoder.int8.ort', 'joiner.int8.ort']:
    raise SystemExit('Expected the three S1 ORT graphs')
config = Path('operators.config').resolve()
create_config_from_models(models, config, True)
reduce_ops(str(config), str(Path('build').resolve()), True, False, False)
PY
# CMake would otherwise add .1 to the SONAME. The S1 sherpa library already
# requires the SDK name libonnxruntime.so and the versioned OrtGetApiBase ABI.
sed -i '/^    VERSION ${ORT_VERSION}$/d; /^    SOVERSION 1$/d' ort/cmake/onnxruntime.cmake
# Tune the baseline ARMv8 code without overriding MLAS per-file ISA settings.
# Keep __FILE__ strings and the ELF build ID independent of mktemp.
flags="-ffile-prefix-map=$work=/usr/src/cmcc-ort "'-O3 -DNDEBUG -mtune=cortex-a53 -ffunction-sections -fdata-sections -fstack-protector-strong'
cmake -S ort/cmake -B build -DCMAKE_BUILD_TYPE=Release \
    -Donnxruntime_CMAKE_DEPS_MIRROR_DIR="$work/mirror" \
    -Donnxruntime_BUILD_SHARED_LIB=ON -Donnxruntime_MINIMAL_BUILD=ON \
    -Donnxruntime_REDUCED_OPS_BUILD=ON -Donnxruntime_BUILD_UNIT_TESTS=OFF \
    -Donnxruntime_DISABLE_EXCEPTIONS=OFF -Donnxruntime_DISABLE_RTTI=ON \
    -Donnxruntime_USE_FULL_PROTOBUF=OFF -Donnxruntime_DISABLE_ML_OPS=ON \
    -Donnxruntime_ENABLE_PYTHON=OFF -Donnxruntime_ENABLE_CPUINFO=OFF \
    -Donnxruntime_USE_KLEIDIAI=OFF -Donnxruntime_BUILD_BENCHMARKS=OFF \
    -DCMAKE_CXX_FLAGS_RELEASE="$flags" -DCMAKE_C_FLAGS_RELEASE="$flags" \
    -DCMAKE_SHARED_LINKER_FLAGS='-Wl,--gc-sections,-z,relro,-z,now,-z,max-page-size=4096'
cmake --build build --parallel "${JOBS:-4}" --target onnxruntime
strip --strip-unneeded build/libonnxruntime.so -o libonnxruntime.so
readelf -d libonnxruntime.so | grep -F 'Library soname: [libonnxruntime.so]'
readelf -Ws libonnxruntime.so | grep -F 'OrtGetApiBase@@VERS_1.28.2'
install -m644 operators.config ort/LICENSE ort/ThirdPartyNotices.txt /out/
install -m755 libonnxruntime.so /out/
