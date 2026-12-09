#!/bin/sh
# MT8516 4.4 BSP scripts/Makefile.lib appends the unpacked size to legacy LZ4.
set -eu
input=$1
output=$2
lz4 -l -9 -f "$input" "$output"
perl -e 'my $size = -s $ARGV[0]; defined $size && $size <= 0xffffffff or die "invalid Image size"; print pack("V", $size)' "$input" >> "$output"
