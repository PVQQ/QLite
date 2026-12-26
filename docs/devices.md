# OpenWrt 机型表

[返回首页](../README.md) · [安装与升级](install.md#openwrt-路由器)

本表列出 Q Lite 在 OpenWrt 上识别的板号。GL.iNet 机型另见[首页](../README.md#机型与安装包)。请先装好带 LuCI 的 OpenWrt，并让设备作为客户端的默认网关。仅用作无线 AP 或交换机时，流量可能绕过 Q Lite。

机型表表示安装器能够识别对应板号和固件目标。自动化测试模拟板号、架构与安装条件，未逐台验证实际硬件。是否需要扩容请以本机检查为准。安装后可在 **诊断 → 设备诊断** 核对机型、可用空间、UDP 组件与接口。

## 先确认自己的硬件版本

用 root 登录路由器，查看板号、固件目标、架构和剩余空间。

```sh
cat /tmp/sysinfo/board_name
grep -E '^(DISTRIB_TARGET|DISTRIB_ARCH)=' /etc/openwrt_release
df -k /usr/lib
```

在下面的表格中搜索第一条命令的完整输出。比如 `tplink,er605-v2` 用 MIPSEL 包，ER605 v1 不在支持范围内。普通 WR3000 v1 也不能按 WR3000U v1 安装。请勿修改板号来跳过检查。

- **空间**　Lite 至少需要 44,800 KiB，Full 至少需要 49,152 KiB。看 `/usr/lib` 所在文件系统的可用空间。升级时也要能放下新包。
- **Cudy**　TR3000 256 MB 版和 WR3000U v1 分区较大。TR3000 128 MB 版、WR3000E/H/P/S、WBR3000UAX 和 M3000 的默认分区偏小，装完系统后可能不够。`ubootmod` 仅指已经采用该布局的设备。
- **小分区机型**　Archer AX80 v1、BE450、RT-AX53U 的默认分区通常放不下，需先扩展可写空间。仅接入 USB 存储不会增加 `/usr/lib` 的空间。Q Lite 不刷机，也不改分区。

板号和架构按 OpenWrt 25.12.7 官方固件目录核对，已对安装器做模拟测试，尚未逐台实机验证。不同固件的组件和分区可能不同，请先[检查兼容性](install.md#检查兼容性)。

## mediatek/filogic · ARM64

[OpenWrt 25.12.7 固件目录](https://downloads.openwrt.org/releases/25.12.7/targets/mediatek/filogic/)

| 机型 | OpenWrt 板号 |
|---|---|
| Cudy TR3000 v1、256 MB v1 | `cudy,tr3000-v1`、`cudy,tr3000-v1-ubootmod`、`cudy,tr3000-256mb-v1` |
| Cudy WR3000U v1 | `cudy,wr3000u-v1` |
| Cudy WR3000E v1 | `cudy,wr3000e-v1`、`cudy,wr3000e-v1-ubootmod` |
| Cudy WR3000H v1 | `cudy,wr3000h-v1`、`cudy,wr3000h-v1-ubootmod` |
| Cudy WR3000P v1 | `cudy,wr3000p-v1`、`cudy,wr3000p-v1-ubootmod` |
| Cudy WR3000S v1 | `cudy,wr3000s-v1`、`cudy,wr3000s-v1-ubootmod` |
| Cudy WBR3000UAX v1 | `cudy,wbr3000uax-v1`、`cudy,wbr3000uax-v1-ubootmod` |
| Cudy M3000 v1/v2 | `cudy,m3000-v1`、`cudy,m3000-v1-ubootmod` |
| Cudy M3000 v2（YT8821） | `cudy,m3000-v2-yt8821`、`cudy,m3000-v2-yt8821-ubootmod` |
| TP-Link TL-XDR4288、TL-XDR6086、TL-XDR6088、TL-XTR8488 | `tplink,tl-xdr4288`、`tplink,tl-xdr6086`、`tplink,tl-xdr6088`、`tplink,tl-xtr8488` |
| TP-Link Archer AX80 v1（含 EU）和 BE450，需扩容 | `tplink,archer-ax80-v1`、`tplink,archer-ax80-v1-eu`、`tplink,be450` |
| 小米 AX3000T | `xiaomi,mi-router-ax3000t`、`xiaomi,mi-router-ax3000t-ubootmod` |
| 小米 WR30U | `xiaomi,mi-router-wr30u-stock`、`xiaomi,mi-router-wr30u-ubootmod` |
| Redmi AX6000 | `xiaomi,redmi-router-ax6000-stock`、`xiaomi,redmi-router-ax6000-ubootmod` |
| 华硕 RT-AX52、RT-AX57M、RT-AX59U | `asus,rt-ax52`、`asus,rt-ax57m`、`asus,rt-ax59u` |
| 华硕 TUF-AX4200、TUF-AX4200Q、TUF-AX6000 | `asus,tuf-ax4200`、`asus,tuf-ax4200q`、`asus,tuf-ax6000` |
| 华硕 ZenWiFi BT8 | `asus,zenwifi-bt8`、`asus,zenwifi-bt8-ubootmod` |
| 中国移动 RAX3000M / RAX3000Me、A10 | `cmcc,rax3000m`、`cmcc,a10-stock`、`cmcc,a10-ubootmod` |
| 京东云 RE-CP-03 | `jdcloud,re-cp-03` |
| H3C Magic NX30 Pro | `h3c,magic-nx30-pro` |
| 360 T7 | `qihoo,360t7`、`qihoo,360t7-ubi` |
| 磊科 N60、N60 Pro | `netcore,n60`、`netcore,n60-pro` |
| JCG Q30 Pro | `jcg,q30-pro` |
| Mercusys MR90X v1（仅单 UBI 布局） | `mercusys,mr90x-v1-ubi` |
| Zyxel EX5601-T0 | `zyxel,ex5601-t0-stock`、`zyxel,ex5601-t0-ubootmod` |
| OpenWrt One | `openwrt,one` |
| Banana Pi BPI-R3、R3 Mini | `bananapi,bpi-r3`、`bananapi,bpi-r3-mini` |
| Banana Pi BPI-R4、R4 Lite、R4 PoE | `bananapi,bpi-r4`、`bananapi,bpi-r4-lite`、`bananapi,bpi-r4-poe`、`bananapi,bpi-r4-2g5` |

## mediatek/mt7622 · ARM64

[OpenWrt 25.12.7 固件目录](https://downloads.openwrt.org/releases/25.12.7/targets/mediatek/mt7622/)

| 机型 | OpenWrt 板号 |
|---|---|
| Redmi AX6S / 小米 AX3200 | `xiaomi,redmi-router-ax6s` |
| Linksys E8450 / Belkin RT3200（仅 UBI 布局） | `linksys,e8450-ubi` |
| Banana Pi BPI-R64 | `bananapi,bpi-r64` |

## ramips/mt7621 · MIPSEL

[OpenWrt 25.12.7 固件目录](https://downloads.openwrt.org/releases/25.12.7/targets/ramips/mt7621/)

| 机型 | OpenWrt 板号 |
|---|---|
| TP-Link ER605 v2 | `tplink,er605-v2` |
| 小米路由器 3G（不含 v2）、3 Pro、4 | `xiaomi,mi-router-3g`、`xiaomi,mi-router-3-pro`、`xiaomi,mi-router-4` |
| 小米 AC2100、Redmi AC2100 | `xiaomi,mi-router-ac2100`、`xiaomi,redmi-router-ac2100` |
| 小米 CR6606、CR6608、CR6609 | `xiaomi,mi-router-cr6606`、`xiaomi,mi-router-cr6608`、`xiaomi,mi-router-cr6609` |
| 华硕 RT-AX54 系列 | `asus,rt-ax54` |
| 华硕 RT-AX53U / RT-AX1800U，需扩容 | `asus,rt-ax53u` |
| H3C TX1800 Plus、TX1801 Plus、TX1806 | `h3c,tx1800-plus`、`h3c,tx1801-plus`、`h3c,tx1806` |
| JCG Q20 | `jcg,q20` |
| Ubiquiti EdgeRouter X、X SFP | `ubnt,edgerouter-x`、`ubnt,edgerouter-x-sfp` |

## qualcommax/ipq807x · ARM64

[OpenWrt 25.12.7 固件目录](https://downloads.openwrt.org/releases/25.12.7/targets/qualcommax/ipq807x/)

| 机型 | OpenWrt 板号 |
|---|---|
| 小米 AX3600、AX9000 | `xiaomi,ax3600`、`xiaomi,ax9000` |
| Redmi AX6 | `redmi,ax6` |
| 华硕 RT-AX89X | `asus,rt-ax89x` |
| Linksys MX4200 v1/v2、MX4300、MX5300、MX8500 | `linksys,mx4200v1`、`linksys,mx4200v2`、`linksys,mx4300`、`linksys,mx5300`、`linksys,mx8500` |
| NETGEAR RAX120 v2 | `netgear,rax120v2` |
| Dynalink DL-WRX36 | `dynalink,dl-wrx36` |
| QNAP 301W | `qnap,301w` |

## ipq40xx/generic · ARM32

[OpenWrt 25.12.7 固件目录](https://downloads.openwrt.org/releases/25.12.7/targets/ipq40xx/generic/)

| 机型 | OpenWrt 板号 |
|---|---|
| Linksys EA8300、MR6350、MR8300、MR9000 | `linksys,ea8300`、`linksys,mr6350`、`linksys,mr8300`、`linksys,mr9000` |
| Linksys WHW01、WHW03、WHW03 v2 | `linksys,whw01`、`linksys,whw03`、`linksys,whw03v2` |

## rockchip/armv8 · ARM64

[OpenWrt 25.12.7 固件目录](https://downloads.openwrt.org/releases/25.12.7/targets/rockchip/armv8/)

| 机型 | OpenWrt 板号 |
|---|---|
| NanoPi R2C、R2C Plus、R2S、R2S Plus | `friendlyarm,nanopi-r2c`、`friendlyarm,nanopi-r2c-plus`、`friendlyarm,nanopi-r2s`、`friendlyarm,nanopi-r2s-plus` |
| NanoPi R3S、R4S、R4S 企业版 | `friendlyarm,nanopi-r3s`、`friendlyarm,nanopi-r4s`、`friendlyarm,nanopi-r4s-enterprise` |
| NanoPi R5C、R5S、R6C、R6S、R76S | `friendlyarm,nanopi-r5c`、`friendlyarm,nanopi-r5s`、`friendlyarm,nanopi-r6c`、`friendlyarm,nanopi-r6s`、`friendlyarm,nanopi-r76s` |
| NanoPC T6 | `friendlyarm,nanopc-t6` |
| Radxa E20C、E25、E52C | `radxa,e20c`、`radxa,e25`、`radxa,e52c` |
| Orange Pi R1 Plus、R1 Plus LTS | `xunlong,orangepi-r1-plus`、`xunlong,orangepi-r1-plus-lts` |
| Banana Pi BPI-R2 Pro | `sinovoip,rk3568-bpi-r2pro` |
| HINLINK H28K | `hinlink,h28k` |
| LinkEase EasePi R1 | `linkease,easepi-r1` |
| FastRhino R66S | `lunzn,fastrhino-r66s` |
| ArmSoM Sige7 | `armsom,sige7` |
