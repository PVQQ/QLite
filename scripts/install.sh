#!/bin/sh
set -eu
umask 022
base=/usr/lib/q-lite
phase=setup
refresh=1
registered() {
    [ "$(ubus list q-lite 2>/dev/null)" = q-lite ]
}
refresh_rpcd() {
    if command -v pidof >/dev/null && ! pidof rpcd >/dev/null 2>&1 &&
       ! /etc/init.d/rpcd running >/dev/null 2>&1; then
        /etc/init.d/rpcd start
    else
        /etc/init.d/rpcd reload
    fi
}
# rpcd executes the plugin by path on each call. Discard the response, which
# can contain node names. An application error can have a successful RPC status.
state_ok() {
    version=$(ubus -t 15 call q-lite state 2>/dev/null | jsonfilter -e '@.version' 2>/dev/null) || return 1
    [ -n "$version" ]
}
ensure_rpcd() {
    if [ "$refresh" = 1 ] || ! state_ok; then
        refresh=1
        phase=rpcd-reload
        echo '正在等待路由器注册 Q Lite…'
        refresh_rpcd >/dev/null 2>&1
        phase=rpcd-register
        n=0
        until registered; do
            [ "$n" -lt 30 ] || exit 1
            sleep 1
            n=$((n+1))
        done
        phase=rpcd-state
        if ! state_ok; then
            sleep 2
            state_ok
        fi
    fi
}

same_file() {
    [ -f "$1" ] && [ -f "$2" ] || return 1
    old=$(sha256sum <"$1") && new=$(sha256sum <"$2") && [ "$old" = "$new" ]
}
start_checked() {
    /etc/init.d/q-lite start || return 1
    n=0
    while :; do
        case "$(cat /var/run/q-lite/status 2>/dev/null)" in
            running) return 0 ;;
            core|timeout|firewall|config|bridge|tproxy|lan|policy|ipv6Unavailable) return 1 ;;
        esac
        [ "$n" -lt 180 ] || return 1
        sleep 1
        n=$((n+1))
    done
}

rollback() {
    trap - EXIT
    trap '' HUP INT TERM
    set +e
    echo "Q ERROR $phase"
    if [ "$phase" = start ]; then /etc/init.d/q-lite stop >/dev/null 2>&1; fi
    while read -r f; do
        if [ "$(readlink "$f")" = "$base/ui$f" ]; then rm -f "$f"; fi
    done <installed
    if [ ! -d pkg ] && [ -d "$base" ]; then mv "$base" pkg || exit 1; fi
    if [ -d previous ]; then
        mv previous "$base" || exit 1
        echo 'Q ROLLBACK 已恢复原程序文件，配置保留。'
    fi
    if [ "$refresh" = 1 ]; then refresh_rpcd >/dev/null 2>&1 || :; fi
    if [ "$resume" = 1 ]; then
        if /etc/init.d/q-lite running >/dev/null 2>&1 || start_checked; then
            echo 'Q RESTORED 已恢复原服务，请检查运行状态。'
        else
            echo 'Q ERROR resume 原服务启动失败，请到管理页检查。'
        fi
    fi
    exit 1
}
# Web upgrades inherit the worker locks, including from v0.5.x.
# The live script may still reference a package predating install-lock.
if [ -f pkg/installer-v2 ] && [ "${QLITE_WEB_RESUME+x}" != x ] && [ "${1:-}" != locked ]; then
    exec pkg/control install-lock "$0"
fi
# Only full installs unpack the alternate rules. Keep the selection inside
# the staged package so a rollback restores the rules and tier together.
if [ -d full ]; then
    mv full/geosite.dat full/geo.json pkg/
    touch pkg/full
fi
if [ -e "$base" ] && [ ! -f "$base/.owned" ]; then echo "Q ERROR conflict";exit 1;fi
[ ! -L "$base" ] || exit 1
if [ ! -d /usr/lib/oui-httpd/rpc ]; then
    rm -rf pkg/ui/usr/share/oui pkg/ui/usr/lib/oui-httpd pkg/ui/usr/share/gl-validator.d pkg/ui/www/views pkg/ui/www/i18n
fi
(cd pkg/ui && find . -type f | cut -c 2-) >pkg/paths
while read -r f; do
    if [ -e "$f" ] || [ -L "$f" ]; then
        [ "$(readlink "$f")" = "$base/ui$f" ] || { echo "Q ERROR conflict";exit 1; }
    fi
done <pkg/paths
# An upgrade with the same plugin and ACL needs no router-wide reload.
rpc=/usr/libexec/rpcd/q-lite
acl=/usr/share/rpcd/acl.d/luci-app-q-lite.json
if [ -x "$rpc" ] && same_file "$rpc" "pkg/ui$rpc" &&
   same_file "$acl" "pkg/ui$acl" && registered; then
    refresh=0
fi
mkdir -p /etc/q-lite /var/run/q-lite
chmod 700 /etc/q-lite /var/run/q-lite
date +%s >pkg/installed-at
touch pkg/.owned installed
resume=0
if [ -x /etc/init.d/q-lite ] && /etc/init.d/q-lite running >/dev/null 2>&1; then resume=1; fi
trap rollback EXIT
trap 'exit 1' HUP INT TERM
if [ -x /etc/init.d/q-lite ] && { [ "$resume" = 1 ] || [ -e /var/run/q-lite/pid ] ||
    [ -e /var/run/q-lite/table ] || [ -e /var/run/q-lite/udp ]; }; then
    phase=stop
    /etc/init.d/q-lite stop
    phase=setup
fi
if [ -d "$base" ]; then mv "$base" previous; fi
mv pkg "$base"
while read -r f; do
    [ -L "$f" ] && continue
    mkdir -p "$(dirname "$f")"
    echo "$f" >>installed
    ln -s "$base/ui$f" "$f"
done <"$base/paths"
rm -f /tmp/luci-indexcache /tmp/luci-indexcache.*
ensure_rpcd
if [ "$resume" = 1 ]; then
    phase=start
    start_checked
fi
trap - EXIT HUP INT TERM
rm -rf previous
echo "Q INSTALLED"
