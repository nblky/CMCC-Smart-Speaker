#!/bin/sh
# Build inside the board U-Boot builder with /work, /project and /out mounted.
set -eu
src=/project/firmware/spl/cold-boot
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
cp /work/src/lib/lzma/LzmaDec.h /work/src/lib/lzma/Types.h .
# The SDK decoder requires memcpy and two cooperative scheduler yield points.
sed -e '/^#include <config.h>/d' -e '/^#include <watchdog.h>/d' \
    -e 's@<linux/string.h>@<string.h>@' -e 's/schedule();/(void)0;/' \
    /work/src/lib/lzma/LzmaDec.c > LzmaDec.c
control=${CMCC_SPL_RAM_CONTROL:-0}
if [ "$control" = 1 ] && [ "${CMCC_SPL_USB_CHECKPOINTS:-0}" != 1 ]; then
    echo "RAM control requires CMCC_SPL_USB_CHECKPOINTS=1" >&2
    exit 1
fi
python3 - "$control" "${CMCC_SPL_ARM64_BRANCH_FILTER:-0}" <<'PY'
import lzma, struct, sys, zlib
from pathlib import Path
if sys.argv[1] == '1':
    # The BootROM USB interface loads a small SRAM program. End the RAM-only
    # exercise in a WFE loop after testing DDR, decompression and its CRC.
    image = bytearray(128)
    struct.pack_into('<II', image, 0, 0xd503205f, 0x17ffffff)
    image[0x38:0x3c] = b'ARM\x64'
    struct.pack_into('<Q', image, 0x40, 0x40080000)
else:
    image = Path('/out/u-boot-cmcc-sl1.bin').read_bytes()
if not (0x60 <= len(image) <= 0x80000 and image[0x38:0x3c] == b'ARM\x64'
        and struct.unpack_from('<Q', image, 0x40)[0] == 0x40080000):
    raise ValueError('unexpected U-Boot image')
filter_enabled = sys.argv[2] == '1'
payload = image
if filter_enabled:
    sys.path.insert(0, '/project/tools')
    from arm64_branch_filter import arm64_branch_filter
    payload = arm64_branch_filter(image, encode=True)
options = dict(id=lzma.FILTER_LZMA1, preset=9, dict_size=1 << 19, lc=2, lp=2, pb=2)
alone = lzma.compress(payload, format=lzma.FORMAT_ALONE, filters=[options])
decoded = lzma.decompress(alone)
if filter_enabled:
    decoded = arm64_branch_filter(decoded, encode=False)
assert decoded == image
packed = alone[:5] + alone[13:]
Path('stage.lzma').write_bytes(packed)
Path('stage-size.h').write_text(f'#define UBOOT_SIZE {len(image)}u\n'
    f'#define UBOOT_CRC 0x{zlib.crc32(image):08x}u\n#define PACKED_SIZE {len(packed)}u\n'
    f'#define UBOOT_BRANCH_FILTER {int(filter_enabled)}\n')
PY
printf '.section .stage,"a"\n.incbin "stage.lzma"\n' > embed.S
flags="-std=c11 -Wall -Wextra -Werror -Os -mcpu=cortex-a35 -mgeneral-regs-only -mstrict-align -fno-builtin -ffreestanding -ffunction-sections -fdata-sections -fno-pie -fno-stack-protector -fstack-usage"
link="-nostdlib -static -no-pie -Wl,-T,$src/cold.ld,--gc-sections,--build-id=none"
if [ "${CMCC_SPL_USB_CHECKPOINTS:-0}" = 1 ] || [ "${CMCC_SPL_DDR1600:-0}" = 1 ]; then
    # Keep the DDR3-1600 production profile and optional handlers inside SRAM.
    flags="$flags -flto"
    link="$link -flto -Os -fstack-usage"
fi
if [ "${CMCC_SPL_DDR1600:-0}" = 1 ]; then
    flags="$flags -DCMCC_SL1_DDR1600"
fi
gcc $flags -D_LZMA_SIZE_OPT -c LzmaDec.c
gcc $flags -c "$src/start.S" embed.S
checkpoint_flags=
if [ "${CMCC_SPL_USB_CHECKPOINTS:-0}" = 1 ]; then
    checkpoint_flags=-DCMCC_SPL_USB_CHECKPOINTS
fi
gcc $flags $checkpoint_flags -c "$src/usb-checkpoint.c"
gcc $flags -I. -I"$src" -I"$src/.." -c "$src/cold.c"
gcc $link start.o cold.o LzmaDec.o embed.o usb-checkpoint.o -o spl.elf
test -z "$(nm -u spl.elf)"
objcopy -O binary spl.elf spl.bin
if [ "$control" = 1 ]; then
    test "$(wc -c < spl.bin)" -le 65536
    cp spl.bin /out/checkpoint-control.bin
    exit 0
fi
mkimage -T mtk_image -n 'media=nand;nandinfo=1g:2k+64;arm64=1' -a 0x201000 -d spl.bin full.img
python3 - <<'PY'
from hashlib import sha256
from pathlib import Path
import struct
full = Path('full.img').read_bytes()
start = full.index(b'MMM\x018\0\0\0FILE_INFO\0')
gfh = bytearray(full[start:])
base, size, maximum, header, trailer, entry = struct.unpack_from('<6I', gfh, 28)
assert (base, header, trailer, entry) == (0x200d00, 0x300, 32, 0x300)
assert size == len(gfh) and size <= 0x2e3bc and size <= maximum <= 0x40000
assert gfh[header:-32] == Path('spl.bin').read_bytes()
assert sha256(gfh[:-32]).digest() == gfh[-32:]
# The board's factory BROM_CFG enables the 5 s key window and leaves the
# flag-triggered timeout disabled. The generic mkimage sets both timeout bits.
cfg = gfh.index(b'MMM\x03\x64\0\x07\0', 0, header)
assert struct.unpack_from('<I', gfh, cfg + 8)[0] == 0x1190
assert struct.unpack_from('<I', gfh, cfg + 0x58)[0] == 5000
struct.pack_into('<I', gfh, cfg + 8, 0x1090)
gfh[-32:] = sha256(gfh[:-32]).digest()
Path('/out/UBOOT-cold.gfh').write_bytes(gfh)
print(f'GFH {size} bytes, SRAM [{base:#x},{base+size:#x}), entry {base+entry:#x}')
PY
cp spl.bin spl.elf stage.lzma /out/
if [ "${CMCC_SPL_REHEARSAL:-1}" = 0 ]; then
    exit 0
fi
# Small USB rehearsal image uses the identical DDR sequence and decoder.
gcc $flags -DCMCC_USB_REHEARSAL -I. -I/reader -I"$src" -I"$src/.." -c "$src/cold.c" -o rehearsal.o
gcc $link start.o rehearsal.o LzmaDec.o -o rehearsal.elf
objcopy -O binary rehearsal.elf /out/rehearsal.bin
test "$(wc -c < /out/rehearsal.bin)" -le 65536
cp *.su /out/
