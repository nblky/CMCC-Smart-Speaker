#!/bin/sh
set -eu
umask 077

case "${1:-}" in
    wifi)
        /sbin/ip link set wlan0 up
        config=/run/cmcc-sl1-wpa/wpa_supplicant.conf
        {
            printf 'ctrl_interface=/run/cmcc-sl1-wpa\n'
            /bin/busybox sed '/^[[:space:]]*ctrl_interface[[:space:]]*=/d' /data/etc/wpa_supplicant.conf
        } > "$config"
        exec /usr/sbin/wpa_supplicant -Dnl80211 -iwlan0 -c "$config"
        ;;
    ssh)
        ssh_home=/data/root
        test -s "$ssh_home/.ssh/authorized_keys"
        chmod 700 "$ssh_home" "$ssh_home/.ssh"
        chmod 600 "$ssh_home/.ssh/authorized_keys"
        dropbear=/data/cmcc-sl1/bin/dropbearmulti
        hostkey=/data/etc/dropbear/dropbear_ed25519_host_key
        if [ ! -s "$hostkey" ]; then
            "$dropbear" dropbearkey -t ed25519 -f "$hostkey" >/dev/null
        fi
        /bin/mount --bind "$ssh_home" /home/root
        exec "$dropbear" dropbear -F -E -r "$hostkey" -p 22
        ;;
    *) echo "Usage: stock-service wifi|ssh" >&2; exit 2 ;;
esac
