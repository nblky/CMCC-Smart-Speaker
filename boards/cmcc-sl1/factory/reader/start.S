.section .text.start, "ax"
.global _start
.extern _bss_start
.extern _bss_end
.extern _stack_top
.extern reader_main

_start:
    msr daifset, #0xf
    ldr x0, =_stack_top
    mov sp, x0

    ldr x1, =_bss_start
    ldr x2, =_bss_end
1:
    cmp x1, x2
    b.hs 2f
    str xzr, [x1], #8
    b 1b
2:
    bl reader_main
3:
    wfe
    b 3b
