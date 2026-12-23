#!/bin/sh
# Run the installed checks both before downloading and before staging.
@CHECKS@
[ "$platform" = "$2" ] || fail package
base=/usr/lib/q-lite
[ -f "$base/.owned" ] && [ ! -L "$base" ] || fail conflict
if [ "$1" = check ]; then
    [ "$mem" -ge 32768 ] || fail ram
    [ "$(df -k /tmp | awk 'END {print $(NF-2)}')" -ge 18432 ] || fail tmp
    exit 0
fi
[ "$1" = install ] || fail mode
stage=$(mktemp -d /usr/lib/.q-lite.XXXXXX)
trap '[ -d "$stage/previous" ] || rm -rf "$stage"' EXIT
cd "$stage"
if [ "$tier" = lite ]; then
    tar xzf "$3" pkg install.sh manifest
else
    tar xzf "$3"
    sha256sum -c full/manifest >/dev/null
fi
sha256sum -c manifest >/dev/null
rm -f "$3"
[ "$(pkg/control state | jsonfilter -e '@.version')" = "$4" ] || fail package
resume=0
if /etc/init.d/q-lite running >/dev/null 2>&1; then resume=1; fi
if ! QLITE_WEB_RESUME=$resume sh install.sh; then
    # The installer restores the old files. Restore its service if it was stopped.
    if [ "$resume" = 1 ] && [ ! -d previous ] && ! /etc/init.d/q-lite running >/dev/null 2>&1; then
        /etc/init.d/q-lite start || :
    fi
    exit 1
fi
