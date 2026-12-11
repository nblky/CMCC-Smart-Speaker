/* SPDX-License-Identifier: GPL-2.0-only */
/* Toolchains without Ingenic mnemonics can assemble the MXU2 encodings.
 * a0 points to 32 consecutive 128-bit vectors followed by the control word.
 */
#include <asm/asm.h>
#include <asm/regdef.h>

	.set noreorder
	.text
	.macro vectors function
	.set vreg, 0
	.rept 32
	.word (0x1c << 26) | (4 << 21) | ((vreg * 16) << 11) | (vreg << 6) | \function
	.set vreg, vreg + 1
	.endr
	.endm

LEAF(x1830_mxu2_store)
	vectors 0x1c			/* su1q */
	.word 0x4bc107fd | (8 << 11)	/* cfcmxu t0, control 31 */
	sw	t0, 512(a0)
	jr	ra
	 nop
	END(x1830_mxu2_store)

LEAF(x1830_mxu2_load)
	lw	t0, 512(a0)
	.word 0x4bc107fc | (8 << 11)	/* ctcmxu control 31, t0 */
	vectors 0x14			/* lu1q */
	jr	ra
	 nop
	END(x1830_mxu2_load)
