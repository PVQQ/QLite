set -eu
umask 077
fail() { echo "Q ERROR $1"; exit 1; }
[ "$(id -u)" = 0 ] && [ -r /etc/openwrt_release ] || fail openwrt
. /etc/openwrt_release
# OpenWrt's package ABI describes the userspace, even on a 64-bit CPU.
case "${DISTRIB_ARCH:-}" in
    arm_cortex-a7|arm_cortex-a7_*) platform=arm32 ;;
    mipsel_24kc|mips_siflower) platform=mipsel ;;
    mips_24kc) platform=mips ;;
    aarch64_cortex-*|aarch64_generic) platform=arm64 ;;
    *) fail arch ;;
esac
# Accept GL.iNet model strings or device-tree IDs, and the Cudy TR3000. Older firmware may
# report only the short model. Reject contradictory IDs for known boards.
cat /tmp/sysinfo/model /tmp/sysinfo/board_name 2>/dev/null | awk -v arch="$DISTRIB_ARCH" -v platform="$platform" '
{
    id = tolower($0)
    if (sub(/^cudy[ ,]+/, "", id)) {
        # The same chip as the GL-MT3000, on OpenWrt itself or a relative of it.
        if (id !~ /^tr3000([- ].*)?$/) next
        if (platform != "arm64") exit 1
        found = 1
        next
    }
    vendor = sub(/^(gl[.]?inet[ ,]+|gl-inet[ ,]+|gl technologies,? +inc[.]?[ ,]+)/, "", id)
    if (sub(/^gl-/, "", id)) vendor = 1
    if (id ~ /^(e750|xe300|ar750s)(v2|[- ].*)?$/) {
        if (platform != "mips") exit 1
        found = 1
    } else if (id ~ /^(mg1300|sft1200|mt1300|mt300n-v2)([- ].*)?$/) {
        if (platform != "mipsel") exit 1
        if (id ~ /^sft1200([- ].*)?$/) opal = 1
        found = 1
    } else if (id ~ /^(a1300|axt1800|ax1800)([- ].*)?$/) {
        if (platform != "arm32" && platform != "arm64") exit 1
        found = 1
    } else if (id ~ /^(mt3000|mt6000|be3600|be6500|be9300|x3000|xe3000|mt3600be|be10000|e5800|x2000)([- ].*)?$/) {
        if (platform != "arm64") exit 1
        found = 1
    } else if (vendor && id ~ /^[a-z]+[0-9]/) found = 1
}
END { if (!found || (arch == "mips_siflower" && !opal)) exit 1 }
' || fail model

# Match the runtime firewall's read-only nft probe. Never consume the
# installer's stdin (the offline installer sends its archive there).
nft_works() {
    command -v nft >/dev/null && nft -c -f - 2>/dev/null <<NFT
table ip q_lite_try {
 set s { type ipv4_addr; flags interval; }
 chain a { type nat hook prerouting priority -105; fib daddr type local return; tcp dport 53 redirect to :19532; }
 chain b { type filter hook input priority -10; ct status dnat accept; }
}
NFT
}
if ! nft_works; then
    [ "$platform" != mips ] && command -v iptables >/dev/null || fail nft
    for table in filter nat; do
        iptables -w 3 -t "$table" -S >/dev/null 2>&1 || fail iptables
    done
fi
for cmd in jsonfilter ubus sha256sum tar gzip awk ip; do command -v "$cmd" >/dev/null || fail "$cmd"; done
[ -x /etc/init.d/rpcd ] || fail rpcd
[ -d /www/luci-static/resources ] || [ -d /usr/lib/oui-httpd/rpc ] || fail luci
[ -s /etc/ssl/certs/ca-certificates.crt ] || fail ca-bundle
space=$(df -k /usr/lib|awk 'END {print $(NF-2)}')
mem=$(awk '/^MemAvailable:/ {print $2}' /proc/meminfo)
# Use total RAM, never free RAM, so the feature set stays stable across boots.
tier=lite
required=44800
if awk '/^MemTotal:/ {ok=($2 >= 196608)} END {exit !ok}' /proc/meminfo; then
    tier=full
    required=49152
fi
[ "$space" -ge "$required" ] || fail "flash $space KiB available, $required KiB required"
[ "$mem" -ge 24576 ] || fail "ram $mem KiB available, 24576 KiB required"
echo "Q READY $DISTRIB_ARCH $space $mem"
