ENTRY(_start)

SECTIONS {
    . = 0x00201000;

    .text : {
        KEEP(*(.text.start))
        *(.text .text.*)
    }

    .rodata : ALIGN(8) {
        *(.rodata .rodata.*)
    }

    .data : ALIGN(8) {
        *(.data .data.*)
    }

    .bss : ALIGN(8) {
        _bss_start = .;
        *(.bss .bss.* COMMON)
        . = ALIGN(8);
        _bss_end = .;
    }

    . = ALIGN(16);
    . += 0x4000; /* 16 KB stack in SRAM */
    _stack_top = .;
}
