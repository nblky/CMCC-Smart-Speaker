#!/usr/bin/env python3
"""Extract NFC-normalized single readings for U+4E00..U+9FFF from mozillazg/pinyin-data."""

import pathlib
import sys
import unicodedata


def main() -> int:
    if len(sys.argv) != 3:
        sys.stderr.write("Usage: make-pinyin.py <input_pinyin_txt> <output_pinyin_tsv>\n")
        return 2

    src_path = pathlib.Path(sys.argv[1])
    dst_path = pathlib.Path(sys.argv[2])

    out = []
    for line in src_path.read_text(encoding="utf-8").splitlines():
        if not line.startswith("U+"):
            continue
        code_part, rest = line.split(":", 1)
        cp = int(code_part[2:], 16)
        if not (0x4E00 <= cp <= 0x9FFF):
            continue
        reading = rest.split("#", 1)[0].strip().split(",", 1)[0].strip()
        if not reading:
            continue
        norm = unicodedata.normalize("NFC", reading)
        out.append(f"{chr(cp)}\t{norm}\n")

    if not out:
        sys.stderr.write(f"Error: wrote 0 entries from {src_path}\n")
        return 1

    dst_path.write_text("".join(out), encoding="utf-8", newline="\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
