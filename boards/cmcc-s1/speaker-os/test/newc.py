# SPDX-License-Identifier: GPL-2.0-only
"""Tiny deterministic initramfs overlay with a separate inode per entry."""


def archive():
    data = bytearray()

    def add(name, permissions, blob=b'', device=(0, 0)):
        name = name.encode() + b'\0'
        fields = (len(data)+1, permissions, 0, 0, 1, 0, len(blob), 0, 0, *device, len(name), 0)
        data.extend(b'070701' + ''.join(f'{n:08x}' for n in fields).encode() + name)
        data.extend(bytes(-len(data) % 4))
        data.extend(blob)
        data.extend(bytes(-len(data) % 4))

    return data, add
