/* AXG BL301 low task. Both the SCPI reply and its destination are word-aligned. */
typedef unsigned int u32;

/* analyze.py supplies the latency, count and all 16 (Hz, mV) pairs in SRAM. */
extern const u32 dvfs_reply[2 + 2 * 16];
_Static_assert(sizeof(dvfs_reply) == 136, "AXG DVFS mailbox ABI");

void get_dvfs_info(u32 domain, volatile u32 *out, volatile u32 *size)
{
    (void)domain; /* S1 shares one CPU clock domain. */
    for (unsigned int i = 0; i < sizeof(dvfs_reply) / sizeof(u32); i++)
        out[i] = dvfs_reply[i];
    *size = sizeof(dvfs_reply);
}
