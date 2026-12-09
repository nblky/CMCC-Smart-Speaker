ENTRY(_start)
SECTIONS {
    . = 0x201000;
    .text : { KEEP(*(.text.entry)) *(.text .text.*) }
    .rodata : { *(.rodata .rodata.*) }
    .data : { *(.data .data.*) }
    .bss (NOLOAD) : ALIGN(8) {
        bss_start = .; *(.bss .bss.* COMMON) . = ALIGN(8); bss_end = .;
    }
    . = ALIGN(16);
    . += 0x800;
    stack_top = .;
    .packed : { compressed_start = .; KEEP(*(.stage)) }
    /* Includes GFH trailer. Stay inside the original file's load footprint. */
    ASSERT(. + 32 <= 0x22f0bc, "cold image exceeds stock SRAM load window")
    /DISCARD/ : { *(.eh_frame*) *(.note*) *(.comment*) }
}
