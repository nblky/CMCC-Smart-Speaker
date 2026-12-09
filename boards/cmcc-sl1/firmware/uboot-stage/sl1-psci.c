// SPDX-License-Identifier: GPL-2.0-or-later
#include <asm/io.h>
#include <asm/psci.h>
#include <asm/secure.h>
#include <asm/system.h>
#include <linux/libfdt.h>
#include "sl1-psci.h"

/* MT8167/MT8516 SPMC CPU registers and per-core reset vectors. */
#define SPM_BASE                  0x10006000UL
#define SPM_CONFIG                (SPM_BASE + 0x000)
#define SPM_CPU_POWER(cpu)        (SPM_BASE + 0xc40 + 4 * (cpu))
#define SPM_SPMC_MODE             (SPM_BASE + 0xc5c)
#define SPM_CONFIG_KEY            0x0b160001
#define SPMC_SW_OVERRIDE          BIT(0)
#define SPMC_CORE_ISOLATION       BIT(1)
#define SPMC_POWER_REQUEST        BIT(2)
#define SPMC_POWER_ACK            BIT(16)

#define MCUCFG_BASE               0x10200000UL
#define MCUCFG_CPU_VECTOR(cpu)    (MCUCFG_BASE + 0x38 + 8 * (cpu))
#define MCUCFG_CPU_RESET_MODE     (MCUCFG_BASE + 0x3c)
#define MCUCFG_AARCH64_CORES      GENMASK(15, 12)

struct sl1_psci_slot {
	u64 entry;
	u64 context;
	u32 state;
	u32 reserved[3];
};

_Static_assert(sizeof(struct sl1_psci_slot) == (1 << SL1_PSCI_SLOT_SHIFT),
	       "PSCI assembly slot size");
_Static_assert(__builtin_offsetof(struct sl1_psci_slot, state) ==
	       SL1_PSCI_SLOT_STATE, "PSCI assembly state offset");

struct sl1_psci_slot sl1_psci_slots[CONFIG_ARMV8_PSCI_NR_CPUS] __secure_data;
u64 sl1_psci_counter_hz __secure_data;
void sl1_psci_secondary_entry(void);

void __secure psci_arch_init(void)
{
	asm volatile("mrs %0, cntfrq_el0" : "=r" (sl1_psci_counter_hz));
	sl1_psci_slots[0].state = SL1_PSCI_RUNNING;

	setbits_le32(MCUCFG_CPU_RESET_MODE, MCUCFG_AARCH64_CORES);
	writel(SPM_CONFIG_KEY, SPM_CONFIG);
	writel(0, SPM_SPMC_MODE);
	for (unsigned int cpu = 1; cpu < CONFIG_ARMV8_PSCI_NR_CPUS; cpu++) {
		sl1_psci_slots[cpu].state = SL1_PSCI_OFFLINE;
		clrbits_le32(SPM_CPU_POWER(cpu), SPMC_SW_OVERRIDE);
		clrbits_le32(SPM_CPU_POWER(cpu), SPMC_CORE_ISOLATION);
	}
	dsb();
}

int __secure psci_version(void)
{
	return ARM_PSCI_VER_1_0;
}

int __secure psci_features(u32 function, u32 queried)
{
	switch (queried) {
	case ARM_PSCI_0_2_FN_PSCI_VERSION:
	case ARM_PSCI_1_0_FN_PSCI_FEATURES:
	case ARM_PSCI_0_2_FN_CPU_ON:
	case ARM_PSCI_0_2_FN64_CPU_ON:
	case ARM_PSCI_0_2_FN_AFFINITY_INFO:
	case ARM_PSCI_0_2_FN64_AFFINITY_INFO:
	case ARM_PSCI_0_2_FN_SYSTEM_RESET:
		return ARM_PSCI_RET_SUCCESS;
	default:
		return ARM_PSCI_RET_NI;
	}
}

s64 __secure psci_affinity_info_64(u64 function, u64 affinity, u64 level)
{
	if (level || affinity >= CONFIG_ARMV8_PSCI_NR_CPUS)
		return ARM_PSCI_RET_INVAL;

	switch (__atomic_load_n(&sl1_psci_slots[affinity].state, __ATOMIC_ACQUIRE)) {
	case SL1_PSCI_RUNNING:
		return PSCI_AFFINITY_LEVEL_ON;
	case SL1_PSCI_STARTING:
		return PSCI_AFFINITY_LEVEL_ON_PENDING;
	default:
		return PSCI_AFFINITY_LEVEL_OFF;
	}
}

int __secure psci_affinity_info(u32 function, u32 affinity, u32 level)
{
	return psci_affinity_info_64(function, affinity, level);
}

s64 __secure psci_cpu_on_64(u64 function, u64 affinity, u64 entry, u64 context)
{
	u32 state, store_status;
	u64 start, now;
	struct sl1_psci_slot *slot;
	ulong power;

	if (affinity >= CONFIG_ARMV8_PSCI_NR_CPUS)
		return ARM_PSCI_RET_INVAL;
	if (entry < 0x40000000 || entry >= 0x48000000 || (entry & 3))
		return ARM_PSCI_RET_INVALID_ADDRESS;

	slot = &sl1_psci_slots[affinity];
	/* Keep the exclusive access in the resident section, including with LTO. */
	asm volatile("1: ldaxr %w0, [%2]\n"
		     "   cbnz %w0, 2f\n"
		     "   stlxr %w1, %w3, [%2]\n"
		     "   cbnz %w1, 1b\n"
		     "   b 3f\n"
		     "2: clrex\n"
		     "3:"
		     : "=&r" (state), "=&r" (store_status)
		     : "r" (&slot->state), "r" (SL1_PSCI_STARTING)
		     : "memory");
	if (state != SL1_PSCI_OFFLINE)
		return state == SL1_PSCI_RUNNING ? ARM_PSCI_RET_ALREADY_ON :
			ARM_PSCI_RET_ON_PENDING;

	power = SPM_CPU_POWER(affinity);
	if ((readl(power) & SPMC_POWER_ACK) || !sl1_psci_counter_hz) {
		__atomic_store_n(&slot->state, SL1_PSCI_OFFLINE, __ATOMIC_RELEASE);
		return ARM_PSCI_RET_INTERNAL_FAILURE;
	}

	slot->entry = entry;
	slot->context = context;
	dsb();
	writel((uintptr_t)sl1_psci_secondary_entry, MCUCFG_CPU_VECTOR(affinity));
	writel(SPM_CONFIG_KEY, SPM_CONFIG);
	setbits_le32(power, SPMC_POWER_REQUEST);

	/* Bound the SPMC wait using the architected physical timer. */
	asm volatile("mrs %0, cntpct_el0" : "=r" (start));
	do {
		if (readl(power) & SPMC_POWER_ACK)
			return ARM_PSCI_RET_SUCCESS;
		asm volatile("mrs %0, cntpct_el0" : "=r" (now));
	} while (now - start < (sl1_psci_counter_hz >> 6));

	/* Keep the slot pending since a power request has already been issued. */
	return ARM_PSCI_RET_INTERNAL_FAILURE;
}

int __secure psci_cpu_on(u32 function, u32 affinity, u32 entry, u32 context)
{
	return psci_cpu_on_64(function, affinity, entry, context);
}

void __secure psci_system_reset(void)
{
	writel(0x1209, 0x10007014UL);
	dsb();
	for (;;)
		asm volatile("wfi");
}

int psci_update_dt(void *fdt)
{
	int ret;

	/* RAM entry through lower EL firmware cannot install our EL3 vectors. */
	if (current_el() != 3)
		return 0;

	ret = fdt_psci(fdt);
	if (ret)
		return ret;
	return fdt_add_mem_rsv(fdt, (ulong)__secure_start,
			       __secure_end - __secure_start);
}
