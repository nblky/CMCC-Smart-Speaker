#!/bin/sh

export LC_ALL=C
failed=0

for hook in /data/autostart.d/*.sh; do
    if [ ! -f "$hook" ] || [ ! -x "$hook" ]; then
        continue
    fi

    printf 'Running %s\n' "$hook"
    "$hook" || {
        status=$?
        printf '%s exited with status %s\n' "$hook" "$status" >&2
        failed=1
    }
done

exit "$failed"
