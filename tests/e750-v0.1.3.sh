#!/bin/sh
# Own only our table, optional UDP chain, and one reserved policy route.
set -eu
d=/var/run/q-lite
mark=0x40000000/0x40000000
skip=0x20000000
unskip=0xdfffffff
table=19534
chain=Q_LITE_UDP
reserved="0.0.0.0/8 10.0.0.0/8 100.64.0.0/10 127.0.0.0/8 169.254.0.0/16 172.16.0.0/12 192.168.0.0/16 224.0.0.0/4 240.0.0.0/4"
ipt() { iptables -w 3 -t mangle "$@"; }
down() {
    if [ -s "$d/udp" ]; then
        dev=$(cat "$d/udp")
        ipt -D PREROUTING -i "$dev" -p udp -j "$chain" 2>/dev/null || :
        ipt -F "$chain" 2>/dev/null || :
        ipt -X "$chain" 2>/dev/null || :
        ip -4 rule del pref 109 fwmark "$mark" lookup "$table" 2>/dev/null || :
        ip -4 route del local 0.0.0.0/0 dev lo table "$table" 2>/dev/null || :
        rm -f "$d/udp"
    fi
    if [ -f "$d/table" ]; then
        nft delete table ip q_lite 2>/dev/null || :
        rm -f "$d/table" "$d/cn"
    fi
}

case "$1" in
 down) down; exit 0;;
 guard|up) dev=$2; addr=$3; udp=$4; quic=$5;;
 *) exit 1;;
esac
case "$dev" in ''|*[!a-zA-Z0-9._-]*) exit 1;; esac
case "$addr" in ''|*[!0-9.]*) exit 1;; esac
if [ "$1" = guard ]; then
    if nft list table ip q_lite >/dev/null 2>&1; then exit 1; fi
    # Only redirected LAN packets may reach the internal listeners.
    nft -f - <<NFT
table ip q_lite {
 chain input {
    type filter hook input priority -10; policy accept;
    iifname "lo" ip daddr $addr udp dport 19532 accept
    iifname "lo" ip daddr $addr tcp dport 19532 accept
    ip daddr $addr tcp dport { 19531,19532 } ct status dnat iifname "$dev" accept
    ip daddr $addr udp dport 19532 ct status dnat iifname "$dev" accept
    ip daddr $addr tcp dport { 19531,19532 } drop
    ip daddr $addr udp dport { 19532,19534 } drop
 }
}
NFT
    touch "$d/table"
    # Mainland ranges for split mode. Xray sends the same ranges direct, so
    # carry on without the set if it cannot be loaded.
    if [ -s "$d/cn.nft" ] && nft -f "$d/cn.nft" 2>/dev/null; then : >"$d/cn"; fi
    rm -f "$d/cn.nft"
    exit 0
fi
[ -f "$d/table" ]
# Look up the route for each address, not once at startup. Without a known exit
# other than the LAN, replies could skip this router, so Xray keeps the traffic.
# The lookup follows marks set so far. For UDP that is before the mangle table,
# for TCP after it. It cannot see ip rules that select on the incoming interface.
direct="ip daddr @cn fib daddr . mark oif exists fib daddr . mark oifname != \"$dev\""
if [ "$udp" = true ]; then
    if ipt -S "$chain" >/dev/null 2>&1 || ip -4 rule show | grep -q '^109:' || [ -n "$(ip -4 route show table "$table" 2>/dev/null)" ]; then exit 1; fi
    echo "$dev" >"$d/udp"
    ip -4 route add local 0.0.0.0/0 dev lo table "$table"
    ip -4 rule add pref 109 fwmark "$mark" lookup "$table"
    ipt -N "$chain"
    # Optional: nft marks mainland UDP just before this chain runs, and clears the
    # mark right after so that routing sees the original. A bit that is already set
    # is not ours and must not let a packet past the proxy. The mark comes first
    # because alone it changes nothing. Undo it if the RETURN is refused.
    if [ -f "$d/cn" ] && nft -f - 2>/dev/null <<NFT
add chain ip q_lite cn_udp { type filter hook prerouting priority -151; policy accept; }
add rule ip q_lite cn_udp iifname "$dev" meta l4proto udp meta mark set meta mark & $unskip
add rule ip q_lite cn_udp iifname "$dev" meta l4proto udp $direct meta mark set meta mark | $skip
add chain ip q_lite cn_unmark { type filter hook prerouting priority -149; policy accept; }
add rule ip q_lite cn_unmark iifname "$dev" meta l4proto udp meta mark & $skip == $skip meta mark set meta mark & $unskip
NFT
    then
        if ipt -A "$chain" -m mark --mark "$skip/$skip" -j RETURN 2>/dev/null; then echo udp >>"$d/cn"
        else nft 'flush chain ip q_lite cn_udp; delete chain ip q_lite cn_udp; flush chain ip q_lite cn_unmark; delete chain ip q_lite cn_unmark' 2>/dev/null || :; fi
    fi
    for port in 53 67 68; do ipt -A "$chain" -p udp --dport "$port" -j RETURN; done
    for net in $reserved; do ipt -A "$chain" -d "$net" -j RETURN; done
    ipt -A "$chain" -d "$addr" -j RETURN
    ipt -A "$chain" -p udp -j TPROXY --on-ip "$addr" --on-port 19534 --tproxy-mark "$mark"
    ipt -A PREROUTING -i "$dev" -p udp -j "$chain"
fi

redirect() {
    nft -f - <<NFT
add chain ip q_lite prerouting { type nat hook prerouting priority -105; policy accept; }
add rule ip q_lite prerouting iifname != "$dev" return
add rule ip q_lite prerouting udp dport 53 redirect to :19532
add rule ip q_lite prerouting tcp dport 53 redirect to :19532
add rule ip q_lite prerouting fib daddr type local return
add rule ip q_lite prerouting ip daddr { 0.0.0.0/8, 10.0.0.0/8, 100.64.0.0/10, 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.168.0.0/16, 224.0.0.0/4, 240.0.0.0/4 } return
$1
add rule ip q_lite prerouting meta l4proto tcp redirect to :19531
NFT
}
# Optional: the kernel forwards mainland TCP itself, after DNS is redirected.
if [ -f "$d/cn" ] && redirect "add rule ip q_lite prerouting $direct return" 2>/dev/null; then echo tcp >>"$d/cn"
else redirect ''; fi
block_quic() {
    nft -f - <<NFT
add chain ip q_lite quic { type filter hook prerouting priority -155; policy accept; }
add rule ip q_lite quic fib daddr type local return
add rule ip q_lite quic ip daddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } return
add rule ip q_lite quic iifname "$dev" udp dport 443 $1
NFT
}
if [ "$quic" = false ]; then
    # An ICMP error lets clients fall back to TCP at once, though Linux limits how
    # many it sends. Rejecting in prerouting needs 5.9, so older kernels drop.
    block_quic 'reject with icmp type port-unreachable' 2>/dev/null || block_quic drop
fi
