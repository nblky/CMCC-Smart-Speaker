#!/bin/sh
# Run inside the configured Linux tree, before building the image and modules.
set -eu
case "${PROFILE:-dev}" in
    dev)
        scripts/config -e DEBUG_KERNEL -e DEBUG_FS -e IKCONFIG -e IKCONFIG_PROC
        ;;
    stable)
        # Linux 7.3 EXPERT selects DEBUG_KERNEL even when explicitly disabled.
        scripts/config -d EXPERT -d DEBUG_KERNEL -d DEBUG_FS -d IKCONFIG -d MAGIC_SYSRQ \
            -d KUNIT -d FTRACE -d DYNAMIC_DEBUG -d DEBUG_INFO -d RUNTIME_TESTING_MENU
        ;;
    *) exit 2 ;;
esac
# The Web UI, upgrade checks and diagnostics depend on /proc/sys/kernel.
required='PROC_FS SYSCTL PRINTK PRINTK_TIME KALLSYMS'
for symbol in $required; do scripts/config -e "$symbol"; done
make olddefconfig
for symbol in $required; do
    grep -qx "CONFIG_$symbol=y" .config || {
        echo "Required kernel option CONFIG_$symbol=y missing after olddefconfig" >&2
        exit 1
    }
done
if [ "${PROFILE:-dev}" = stable ]; then
    if grep -E '^CONFIG_(DEBUG_KERNEL|DEBUG_FS|MAGIC_SYSRQ|IKCONFIG|KUNIT|FTRACE|DYNAMIC_DEBUG|DEBUG_INFO)=[ym]$' .config; then
        echo 'Test facilities still enabled in stable profile' >&2
        exit 1
    fi
else
    for symbol in DEBUG_FS IKCONFIG_PROC; do grep -qx "CONFIG_$symbol=y" .config; done
fi
