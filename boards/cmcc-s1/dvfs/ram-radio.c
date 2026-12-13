// SPDX-License-Identifier: GPL-2.0-only
/* In the NAND-free test kernel, use the addresses read from this same board
 * just before reboot. The reusable image contains no per-unit identity. */
#include <linux/cmcc-radio.h>
#include <linux/errno.h>
#include <linux/init.h>
#include <linux/string.h>

static struct cmcc_radio identity;
static bool valid;

static int __init s1_ram_radio(char *arg)
{
	valid = strlen(arg) == 35 && arg[17] == ',' &&
		cmcc_parse_mac(arg, 17, identity.wifi) &&
		cmcc_parse_mac(arg + 18, 17, identity.bt) &&
		memcmp(identity.wifi, identity.bt, ETH_ALEN);
	return 1;
}
__setup("s1_ram_radio=", s1_ram_radio);

int cmcc_factory_read(struct cmcc_radio *radio)
{
	if (!valid)
		return -ENODATA;
	*radio = identity;
	return 0;
}
