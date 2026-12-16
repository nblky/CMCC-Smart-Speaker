/* SPDX-License-Identifier: GPL-2.0-only */
/* Only compiled into the S1 migration kernel. U-Boot can supply a separate
 * NAND DTB so changing just the embedded DTB would not work on all units. */
#include <crypto/sha2.h>
#include <linux/sizes.h>
#include <linux/hex.h>

static bool cmcc_migrating;
static u8 cmcc_target[SHA256_DIGEST_SIZE];
static u8 cmcc_image_id[20];
static char cmcc_legacy[16];

static int __init cmcc_migration_target(char *arg)
{
	/* Padded SHA-256, Android image ID and old key-specific label. */
	cmcc_migrating = arg && strlen(arg) == 122 && arg[64] == ':' &&
		!memcmp(arg + 105, ":S1R-", 5) &&
		!hex2bin(cmcc_target, arg, sizeof(cmcc_target)) &&
		!hex2bin(cmcc_image_id, arg + 65, sizeof(cmcc_image_id));
	if (cmcc_migrating)
		memcpy(cmcc_legacy, arg + 106, sizeof(cmcc_legacy));
	return 1;
}
__setup("cmcc_s1_migrate=", cmcc_migration_target);

/* Make the decision before partition registration. Never write flash from
 * the parser. The full hash includes erased padding: a torn installation can
 * have a perfectly valid first page. All read failures keep the DT default. */
static bool cmcc_recovery_window(struct mtd_info *master,
				 const struct mtd_partition *part)
{
	struct sha256_ctx ctx;
	u8 digest[SHA256_DIGEST_SIZE];
	u8 *buf;
	size_t done, pos;
	int ret;
	bool open = false;

	if (!cmcc_migrating || master->parent || !of_machine_is_compatible("cmcc,cmcc-s1") ||
	    !part->name || strcmp(part->name, "recovery") ||
	    part->offset != 0x01400000 || part->size != SZ_16M ||
	    !mtd_type_is_nand(master) || master->size != SZ_256M ||
	    master->erasesize != SZ_128K || master->writesize != SZ_2K)
		return false;
	buf = kmalloc(SZ_4K, GFP_KERNEL);
	if (!buf)
		return false;
	sha256_init(&ctx);
	for (pos = 0; pos < part->size; pos += SZ_4K) {
		if (!(pos % SZ_128K) && mtd_block_isbad(master, part->offset + pos))
			goto out;
		ret = mtd_read(master, part->offset + pos, SZ_4K, &done, buf);
		if ((ret && !mtd_is_bitflip(ret)) || done != SZ_4K)
			goto out;
		/* Legacy, erased during an update, or our incomplete v3 image.
		 * Userspace additionally requires a valid backup to resume. */
		if (!pos && memchr_inv(buf, 0xff, SZ_2K)) {
			if (memcmp(buf, "ANDROID!", 8))
				goto out;
			if (memcmp(buf + 48, cmcc_legacy, 16) &&
			    (memcmp(buf + 48, "CMCC-S1-REC-v3\0", 16) ||
			     memcmp(buf + 576, cmcc_image_id, sizeof(cmcc_image_id))))
				goto out;
		}
		sha256_update(&ctx, buf, SZ_4K);
		cond_resched();
	}
	sha256_final(&ctx, digest);
	open = memcmp(digest, cmcc_target, sizeof(digest)) != 0;
out:
	kfree(buf);
	pr_info("CMCC-S1 migration: recovery %s\n", open ? "pending" : "protected");
	return open;
}
