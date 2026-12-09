#!/bin/sh
set -eu
# dnsmasq is started only when provisioning is requested.
if [ -f "$1/etc/init.d/S80dnsmasq" ]; then
    unlink "$1/etc/init.d/S80dnsmasq"
fi
dest=$1/etc/cmcc-s1-upgrade.pub
if [ -r /cmcc-s1-upgrade.pub ]; then
    install -m 0644 /cmcc-s1-upgrade.pub "$dest"
else
    rm -f "$dest"
fi
