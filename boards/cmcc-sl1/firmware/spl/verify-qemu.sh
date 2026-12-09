#!/bin/sh
set -eu

src=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
project=$(dirname "$(dirname "$src")")
output="$project/output/spl-ddr-test"
mkdir -p "$output"

docker run --rm --platform linux/arm64 --network none \
    -v "$src:/src:ro" -v "$output:/out" -w /out \
    cmcc-sl1-ubuild:2026.01 sh -ec '
        gcc -std=c11 -Wall -Wextra -Werror -Os -mcpu=cortex-a35 -mgeneral-regs-only \
            -ffreestanding -fno-stack-protector -fno-pie \
            -c /src/ddr-test.c -o ddr-test.o
        test -z "$(nm -u ddr-test.o)"
        gcc -Wall -Wextra -Werror -Os -mcpu=cortex-a35 -mgeneral-regs-only \
            -ffreestanding -fno-stack-protector -fno-pie -no-pie -nostdlib -static \
            -Wl,-Ttext=0x40200000,--build-id=none \
            /src/ddr-test-qemu.c ddr-test.o -o ddr-test-qemu.elf
    '

exec qemu-system-aarch64 -M virt,virtualization=on -cpu cortex-a53 -m 128M \
    -display none -serial none -monitor none \
    -semihosting-config enable=on,target=native \
    -device "loader,file=$output/ddr-test-qemu.elf,cpu-num=0"
