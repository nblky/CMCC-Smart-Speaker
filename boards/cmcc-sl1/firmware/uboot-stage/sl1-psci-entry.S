/* SPDX-License-Identifier: GPL-2.0-or-later */
#include <linux/linkage.h>
#include "sl1-psci.h"

.pushsection ._secure.text, "ax"
.align 4
ENTRY(sl1_psci_secondary_entry)
	msr	daifset, #0xf
	adr	x4, el3_exception_vectors
	msr	vbar_el3, x4

	/* Cortex-A35 cluster coherency before accessing the mailbox. */
	mrs	x4, s3_1_c15_c2_1
	orr	x4, x4, #0x40
	msr	s3_1_c15_c2_1, x4
	isb

	adr	x4, sl1_psci_counter_hz
	ldr	x4, [x4]
	msr	cntfrq_el0, x4

	/* GICv2 banked SGI/PPI security and secure CPU interface. */
	mov	x4, #0x10310000
	mov	w5, #-1
	str	w5, [x4, #0x80]
	mov	x4, #0x10320000
	mov	w5, #0x1e7
	str	w5, [x4]
	mov	w5, #0x80
	str	w5, [x4, #4]

	mrs	x4, mpidr_el1
	and	x4, x4, #0xff
	adr	x5, sl1_psci_slots
	add	x5, x5, x4, lsl #SL1_PSCI_SLOT_SHIFT
	ldp	x6, x0, [x5]
	add	x5, x5, #SL1_PSCI_SLOT_STATE

	/* Match the boot CPU's non-secure Linux entry level. */
	mov	x4, #0x531
	msr	scr_el3, x4
	isb
	mov	x4, #0x80000000
	msr	hcr_el2, x4
	msr	cptr_el3, xzr
	mov	x4, #0x33ff
	msr	cptr_el2, x4
	mov	x4, #3
	msr	cnthctl_el2, x4
	msr	cntvoff_el2, xzr
	msr	vttbr_el2, xzr
#ifdef CONFIG_ARMV8_SWITCH_TO_EL1
	movz	x4, #0x0800
	movk	x4, #0x30d0, lsl #16
	msr	sctlr_el1, x4
	mov	x4, #0x3c5
#else
	mov	x4, #0x3c9
#endif
	msr	spsr_el3, x4
	msr	elr_el3, x6
	mov	w4, #SL1_PSCI_RUNNING
	stlr	w4, [x5]
	mov	x1, xzr
	mov	x2, xzr
	mov	x3, xzr
	dsb	sy
	isb
	eret
ENDPROC(sl1_psci_secondary_entry)
.popsection
