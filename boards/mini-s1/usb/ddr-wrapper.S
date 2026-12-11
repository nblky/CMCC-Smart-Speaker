/* SPDX-License-Identifier: GPL-2.0-only */
.set noreorder
.set noat
.text
addiu $sp, $sp, -64
sw $ra, 60($sp)
sw $gp, 56($sp)
sw $k0, 52($sp)
sw $k1, 48($sp)
sw $a0, 44($sp)
sw $a1, 40($sp)
sw $a2, 36($sp)
sw $a3, 32($sp)
mfhi $t0
sw $t0, 28($sp)
mflo $t0
sw $t0, 24($sp)

# Call the board initializer in the stock SPL. Its NAND entry is replaced by a return.
lui $t9, 0x8000
ori $t9, $t9, 0x1a64
jalr $t9
nop

# Leave a marker through the uncached DDR mapping.
lui $t0, 0xa200
lui $t1, 0x4d49
ori $t1, $t1, 0x4e49
sw $t1, 0($t0)
sync

lw $t0, 28($sp)
mthi $t0
lw $t0, 24($sp)
mtlo $t0
lw $a3, 32($sp)
lw $a2, 36($sp)
lw $a1, 40($sp)
lw $a0, 44($sp)
lw $k1, 48($sp)
lw $k0, 52($sp)
lw $gp, 56($sp)
lw $ra, 60($sp)
jr $ra
addiu $sp, $sp, 64
