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
# Use the exact OpenWrt board ID. Marketing names can cover several chips
# or flash layouts. Only older GL.iNet and TR3000 builds need a model fallback.
board=$(cat /tmp/sysinfo/board_name 2>/dev/null || :)
case "$board" in
    cudy,tr3000-v1|cudy,tr3000-v1-ubootmod|cudy,tr3000-256mb-v1|\
    cudy,wr3000u-v1|\
    cudy,wr3000e-v1|cudy,wr3000e-v1-ubootmod|\
    cudy,wr3000h-v1|cudy,wr3000h-v1-ubootmod|\
    cudy,wr3000p-v1|cudy,wr3000p-v1-ubootmod|\
    cudy,wr3000s-v1|cudy,wr3000s-v1-ubootmod|\
    cudy,wbr3000uax-v1|cudy,wbr3000uax-v1-ubootmod|\
    cudy,m3000-v1|cudy,m3000-v1-ubootmod|\
    cudy,m3000-v2-yt8821|cudy,m3000-v2-yt8821-ubootmod|\
    tplink,tl-xdr4288|tplink,tl-xdr6086|tplink,tl-xdr6088|tplink,tl-xtr8488|\
    tplink,archer-ax80-v1|tplink,archer-ax80-v1-eu|tplink,be450|\
    xiaomi,mi-router-ax3000t|xiaomi,mi-router-ax3000t-ubootmod|\
    xiaomi,mi-router-wr30u-stock|xiaomi,mi-router-wr30u-ubootmod|\
    xiaomi,redmi-router-ax6000-stock|xiaomi,redmi-router-ax6000-ubootmod|\
    asus,rt-ax52|asus,rt-ax57m|asus,rt-ax59u|\
    asus,tuf-ax4200|asus,tuf-ax4200q|asus,tuf-ax6000|\
    asus,zenwifi-bt8|asus,zenwifi-bt8-ubootmod|\
    cmcc,rax3000m|cmcc,a10-stock|cmcc,a10-ubootmod|\
    jdcloud,re-cp-03|\
    h3c,magic-nx30-pro|\
    qihoo,360t7|qihoo,360t7-ubi|\
    netcore,n60|netcore,n60-pro|\
    jcg,q30-pro|\
    mercusys,mr90x-v1-ubi|\
    zyxel,ex5601-t0-stock|zyxel,ex5601-t0-ubootmod|\
    openwrt,one|\
    bananapi,bpi-r3|bananapi,bpi-r3-mini|\
    bananapi,bpi-r4|bananapi,bpi-r4-lite|bananapi,bpi-r4-poe|bananapi,bpi-r4-2g5)
        target=mediatek/filogic ;;
    xiaomi,redmi-router-ax6s|\
    linksys,e8450-ubi|\
    bananapi,bpi-r64)
        target=mediatek/mt7622 ;;
    tplink,er605-v2|\
    xiaomi,mi-router-3g|xiaomi,mi-router-3-pro|xiaomi,mi-router-4|\
    xiaomi,mi-router-ac2100|xiaomi,redmi-router-ac2100|\
    xiaomi,mi-router-cr6606|xiaomi,mi-router-cr6608|xiaomi,mi-router-cr6609|\
    asus,rt-ax54|\
    asus,rt-ax53u|\
    h3c,tx1800-plus|h3c,tx1801-plus|h3c,tx1806|\
    jcg,q20|\
    ubnt,edgerouter-x|ubnt,edgerouter-x-sfp)
        target=ramips/mt7621 ;;
    xiaomi,ax3600|xiaomi,ax9000|\
    redmi,ax6|\
    asus,rt-ax89x|\
    linksys,mx4200v1|linksys,mx4200v2|linksys,mx4300|linksys,mx5300|linksys,mx8500|\
    netgear,rax120v2|\
    dynalink,dl-wrx36|\
    qnap,301w)
        target=qualcommax/ipq807x ;;
    linksys,ea8300|linksys,mr6350|linksys,mr8300|linksys,mr9000|\
    linksys,whw01|linksys,whw03|linksys,whw03v2)
        target=ipq40xx/generic ;;
    friendlyarm,nanopi-r2c|friendlyarm,nanopi-r2c-plus|friendlyarm,nanopi-r2s|friendlyarm,nanopi-r2s-plus|\
    friendlyarm,nanopi-r3s|friendlyarm,nanopi-r4s|friendlyarm,nanopi-r4s-enterprise|\
    friendlyarm,nanopi-r5c|friendlyarm,nanopi-r5s|friendlyarm,nanopi-r6c|friendlyarm,nanopi-r6s|friendlyarm,nanopi-r76s|\
    friendlyarm,nanopc-t6|\
    radxa,e20c|radxa,e25|radxa,e52c|\
    xunlong,orangepi-r1-plus|xunlong,orangepi-r1-plus-lts|\
    sinovoip,rk3568-bpi-r2pro|\
    hinlink,h28k|\
    linkease,easepi-r1|\
    lunzn,fastrhino-r66s|\
    armsom,sige7)
        target=rockchip/armv8 ;;
    cudy,*|tplink,*) fail model ;;
    *)
        target=
        model=$(cat /tmp/sysinfo/model 2>/dev/null || :)
        # Some older TR3000 builds have no device-tree ID.
        case "$board" in
            *,*) ;;
            *)
                if printf '%s\n' "$model" | grep -Eiq '^cudy tr3000( 256mb)?( v1)?( \(openwrt u-boot layout\))?$'; then
                    target=mediatek/filogic
                fi ;;
        esac ;;
esac

if [ -n "$target" ]; then
    [ "${DISTRIB_TARGET:-$target}" = "$target" ] || fail model
    case "$target" in
        ramips/mt7621) [ "$DISTRIB_ARCH" = mipsel_24kc ] || fail model ;;
        ipq40xx/generic) [ "$platform" = arm32 ] || fail model ;;
        *) [ "$platform" = arm64 ] || fail model ;;
    esac
    [ -d /www/luci-static/resources ] || fail luci
else
    printf '%s\n' "$model" "$board" | awk -v arch="$DISTRIB_ARCH" -v platform="$platform" '
{
    id = tolower($0)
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
fi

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
# The web updater accepts up to 17 MiB. On tmpfs the archive and
# decompressor share the same available memory. The streamed SSH installer
# needs no room for a second, compressed copy.
check_download() {
    need=32768
    if awk '$2 == "/tmp" {ram = ($3 == "tmpfs" || $3 == "ramfs")} END {exit !ram}' /proc/mounts; then
        need=$((24576 + 17408))
    fi
    [ "$mem" -ge "$need" ] || fail "ram $mem KiB available, $need KiB required"
    tmp_space=$(df -k /tmp | awk 'END {print $(NF-2)}')
    [ "$tmp_space" -ge 18432 ] || fail "tmp $tmp_space KiB available, 18432 KiB required"
}
echo "Q READY $DISTRIB_ARCH $space $mem"
