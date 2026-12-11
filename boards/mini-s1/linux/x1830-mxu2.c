// SPDX-License-Identifier: GPL-2.0-only
/* User-mode MXU2 on the X1830. The scheduler owns all hardware context. */
#include <linux/init.h>
#include <linux/sched.h>
#include <linux/sched/task_stack.h>
#include <asm/cop2.h>
#include <asm/hazards.h>
#include <asm/mipsregs.h>
#include <asm/ptrace.h>

void x1830_mxu2_store(struct x1830_mxu2_state *state);
void x1830_mxu2_load(const struct x1830_mxu2_state *state);

static void x1830_mxu2_context(struct task_struct *task, bool save)
{
	unsigned long flags;
	u32 status;

	local_irq_save(flags);
	status = read_c0_status();
	set_c0_status(ST0_CU2);
	instruction_hazard();
	if (save)
		x1830_mxu2_store(&task->thread.mxu2);
	else
		x1830_mxu2_load(&task->thread.mxu2);
	write_c0_status(status);
	instruction_hazard();
	local_irq_restore(flags);
}

void x1830_mxu2_save(struct task_struct *task)
{
	x1830_mxu2_context(task, true);
}

void x1830_mxu2_restore(struct task_struct *task)
{
	x1830_mxu2_context(task, false);
}

static int x1830_mxu2_trap(struct notifier_block *nb, unsigned long action,
			   void *data)
{
	struct pt_regs *regs = data;

	if (action != CU2_EXCEPTION || !user_mode(regs) || (regs->cp0_status & ST0_CU2))
		return NOTIFY_DONE;
	preempt_disable();
	x1830_mxu2_restore(current);
	current->thread.mxu2_used = true;
	regs->cp0_status |= ST0_CU2;
	preempt_enable();
	return NOTIFY_STOP;
}

static int __init x1830_mxu2_init(void)
{
	if (x1830_mxu2_present())
		return cu2_notifier(x1830_mxu2_trap, 0);
	return 0;
}
early_initcall(x1830_mxu2_init);
