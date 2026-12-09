// SPDX-License-Identifier: GPL-2.0-or-later
#ifndef CMCC_SL1_NAND_READ_H
#define CMCC_SL1_NAND_READ_H

#include <linux/types.h>

#define CMCC_NAND_PAGE_SIZE 2048U

int cmcc_nand_read(u32 offset, void *buffer, size_t length, u32 *failed_page);

int cmcc_erase_trial_record(void);

#endif
