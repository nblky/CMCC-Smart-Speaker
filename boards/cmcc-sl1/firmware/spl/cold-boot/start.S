/* SPDX-License-Identifier: GPL-2.0-or-later */
.section .text.entry,"ax"
.global _start
_start:
    msr daifset, #0xf
    ldr x0, =stack_top
    mov sp, x0
    ldr x1, =bss_start
    ldr x2, =bss_end
1:  cmp x1, x2
    b.hs 2f
    str xzr, [x1], #8
    b 1b
2:  bl cold_main
3:  wfe
    b 3b
