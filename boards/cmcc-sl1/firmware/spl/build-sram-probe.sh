#!/bin/sh
set -eu

if [ "$#" -lt 2 ] || [ "$#" -gt 3 ]; then
    echo "Usage: $0 MASKS_JSON NAND_READER_SRC_DIR [OUTPUT_DIR]" >&2
    exit 2
fi

src=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
project=$(dirname "$(dirname "$src")")
operations=$(CDPATH='' cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")
transport=$(CDPATH='' cd -- "$2" && pwd)
output=${3:-"$project/output/spl-ddr-test"}
mkdir -p "$output"
output=$(CDPATH='' cd -- "$output" && pwd)

python3 - "$operations" "$output/ddr-steps.inc" <<'PY'
import json
import sys
from pathlib import Path

banks = {0x10000000, 0x10018000, 0x10205000, 0x10206000,
         0x10207000, 0x10211000, 0x10212000}
steps = []
for operation in json.loads(Path(sys.argv[1]).read_text()):
    if "wait_us" in operation:
        usec = operation["wait_us"]
        if type(usec) is not int or not 0 < usec <= 1000:
            sys.exit("Invalid DDR delay")
        steps.append(f"    {{0u, 0u, {usec}u}},")
        continue
    address, mask, value = (int(operation[key], 16) for key in ("address", "mask", "value"))
    if address % 4 or address & ~0xfff not in banks:
        sys.exit(f"Unexpected DDR register {address:#x}")
    if not 0 <= mask <= 0xffffffff or not 0 <= value <= 0xffffffff or value & ~mask:
        sys.exit(f"Invalid mask or value for DDR register {address:#x}")
    steps.append(f"    {{{address:#010x}u, {mask:#010x}u, {value:#010x}u}},")
if not steps:
    sys.exit("DDR operation list is empty")
Path(sys.argv[2]).write_text("\n".join(steps) + "\n")
PY

docker run --rm --platform linux/arm64 --network none \
    -v "$src:/src:ro" -v "$transport:/reader:ro" -v "$output:/out" -w /out \
    -e "CMCC_RECOVERY_HANDOFF=${CMCC_RECOVERY_HANDOFF:-0}" \
    cmcc-sl1-ubuild:2026.01 sh -ec '
        recovery_flag=
        if [ "$CMCC_RECOVERY_HANDOFF" = 1 ]; then recovery_flag=-DCMCC_RECOVERY_HANDOFF; fi
        gcc $recovery_flag -std=c11 -Wall -Wextra -Werror -Os -mcpu=cortex-a35 -mgeneral-regs-only \
            -ffreestanding -fno-stack-protector -fno-pie -no-pie -nostdlib -static \
            -ffunction-sections -fdata-sections -fno-asynchronous-unwind-tables \
            -I/reader -I/out -Wl,-T,/reader/linker.ld,--gc-sections,--build-id=none \
            /reader/start.S /src/ddr-sram-probe.c /src/ddr-test.c -o ddr-sram-probe.elf
        test -z "$(nm -u ddr-sram-probe.elf)"
        test "$(nm ddr-sram-probe.elf | awk '"'"'$3 == "_start" { print $1 }'"'"')" = 0000000000201000
        objcopy -O binary ddr-sram-probe.elf ddr-sram-probe.bin
        size ddr-sram-probe.elf
    '
