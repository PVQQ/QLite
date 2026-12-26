# 小型中继设备调研

调研日期：2026-12-22。目标是找一台比旅行路由器更小的设备，连接上级 Wi-Fi，同时开自己的热点，并运行 Q Lite。

资料来源包括源码、厂家资料和公开评测。价格是调研当天的网页价，不含存储卡、运费和关税。

## 结论

1. 先完成 GL.iNet 路由器的支持。小型设备排在后面。
2. 小型设备优先试 **NanoPi Zero2**，加 RTL8822CE 无线模块。带外壳约 5×5×2.5 厘米，约 $42，天线可能另计。要稳定使用，很可能还得加一个 USB 网卡，让两块无线分工。
3. Raspberry Pi Zero 2 W 可以做，但只有 2.4 GHz，速度估计约 15 Mbps，还要为 Pi OS 另写服务和界面。暂不移植。
4. 任何设备都先单独测中继，稳定后再装 Q Lite，以免把无线问题当成 Q Lite 的问题。

## 难点在无线

中继时，设备既是上级 Wi-Fi 的客户端，又是自己热点的接入点。只有一块无线时有两个限制：

- **速度减半。** 同一份数据要收一次、发一次。
- **两边要在同一信道。** 上级换信道时，热点也要跟着换，已连接的设备会短暂掉线。上级连不上时，OpenWrt 还可能让热点一起停掉，这时连管理页面也打不开。

Zero 2 W 还有一个驱动问题。它用的 SYN43436P 芯片会让两边落在不同信道上轮流工作，转发的数据因此大量丢失。树莓派在 2026-11-19 合并了修复 [1]。查源码的结果如下。

| 系统 | 是否包含修复 |
| --- | --- |
| Raspberry Pi 内核 `6.18.65`（标签 `stable_20261127`） | 有 |
| Raspberry Pi 内核 `6.18.60` 及更早的 6.18 标签，`rpi-6.12.y` 分支 | 没有 |
| OpenWrt 开发版（main，2026-12-21） | 有 |
| OpenWrt 25.12 和 24.10 分支 | 没有 |

所以用 OpenWrt 稳定版在 Zero 2 W 上做单无线中继会不可靠。两块无线各管一边时，按成因推断不会触发这个问题。

## Raspberry Pi Zero 2 W

四核 Cortex-A53 1 GHz，512 MB 内存，只有 2.4 GHz [2]。它是 ARM64，可以试用现有的 ARM64 内核。Zero W 是另一款，单核 ARMv6，需要单独的安装包，性能也弱得多，不建议。

**已有项目**

- [pi-travel-router](https://github.com/NicoMancinelli/pi-travel-router) 在 Pi OS 上用 `wlan0` 连上级、`uap0` 开热点。它的文档写 2.4 GHz 实际约 33 Mbps，也承认少量设备时会有延迟和掉线。仓库里的热点测速表还是空的，没有中继的实测数据。
- 树莓派论坛有用户确认 Zero 2 W 能用一块无线同时连接和开热点 [3]。
- [Zero2W-Network-Assistant](https://github.com/vick414/Zero2W-Network-Assistant) 的上级和下级都走有线，不是无线中继。

**移植到 Pi OS 的工作量**

| 部分 | 情况 |
| --- | --- |
| Xray 内核、节点、订阅、分流、DNS | 沿用 |
| 防火墙脚本 | 基本沿用。Pi 的 6.18 内核配置包含 TPROXY、FIB 和重定向模块 |
| 管理界面 | 页面沿用，需要另写带登录的网页服务 |
| 开机服务、安装、卸载 | 重写。现有脚本依赖 procd、ubus 和 LuCI |
| 热点、中继、酒店登录页 | 新增 |

**加密。** 资料称这颗芯片没有 AES 指令，ChaCha20 会更快 [4]。到手后用 `grep -m1 aes /proc/cpuinfo` 确认，没有输出就是没有。

### 两块 Zero 2 W 叠在一起

一块连上级，一块开热点，中间用 USB 相连，其中一块伪装成 USB 网卡。这样可行，但不划算：

- 两块都只有 2.4 GHz，距离又近，用信道 1 和 11 也会互相干扰 [5]。估计最好 20 到 30 Mbps。
- 两套系统、两张存储卡，任何一块出问题都会断网。

一块 Zero 2 W 加一个 5 GHz USB 网卡更合适。优先选 MT7612U 芯片，Pi OS 自带驱动，也支持开热点 [6]。需要 OTG 转接头和充足的供电。两块无线分工后还可以改用 OpenWrt，省去 Pi OS 的移植。这一点是推断。

## NanoPi 系列

都来自 FriendlyELEC，使用基于 OpenWrt 的 FriendlyWrt，适配工作预计比 Pi OS 少得多。

| 型号 | 处理器 | 带壳尺寸和重量 | 约价（含外壳和无线，天线可能另计） | 判断 |
| --- | --- | --- | --- | --- |
| **Zero2** [7] | RK3528A，4×A53 | 49.5×49.5×25 mm，86.5 g | $42 | 首选 |
| R5C [8] | RK3568B2，4×A55 | 62.5×62.5×29 mm，149 g | $97 | 最稳妥，但更大更贵 |
| R28S [9] | RK3528A，4×A53 | 49.5×49.5×24 mm，77.5 g | $32 | 暂不考虑 |
| R76S [10] | RK3576，4×A72 + 4×A53 | 62.5×62.5×29 mm，145.5 g | $94 | 性能过剩 |

- **Zero2** 有 M.2 无线插槽和一个 USB 2.0 口，中继不稳时可以再插 USB 网卡。官方 OpenWrt 还没有它，目前只能依赖厂家更新。开发版已加入处理器相同的 R28S，以后有可能支持 Zero2。厂家商店里的无线模块注明只含模块，天线可能要另买。
- **R5C** 有官方 OpenWrt 稳定版，并带有 RTL8822CE 驱动。厂家文档写了同时连接上级和开热点的步骤 [11]。有用户在官方 OpenWrt 快照上用它做旅行路由，上级一断热点就跟着停。装 travelmate 后有改善，最后还是加了第二块 USB 网卡 [12]。Zero2 用同款无线模块，可能遇到同样的问题。
- **R28S** 自带 Wi-Fi 6，但厂家没有公布芯片型号，评测怀疑是 AIC8800 [13]。查 Linux 7.4 开发版源码，没有这个厂商的无线驱动。它也没有可以插网卡的 USB 口。

RTL8822CE 支持 5 GHz。评测列出的 R5C 速度是收 276 Mbps、发 156 Mbps [14]，没有说明频段和测法。中继时收发轮流占用同一块无线，按这组数字计算，理论上限约 99 Mbps，实际会明显更低，但应仍快于 Zero 2 W。

## 其他设备

| 设备 | 结果 |
| --- | --- |
| Radxa Zero 3W | 65×30 mm，处理器较好，但无线用 AIC8800，驱动不在主线 Linux 里 [15]。不考虑 |
| UniFi Travel Router | 96×65×12.5 mm，89 g [16]，很薄。使用厂家自己的系统，没有查到可以安装 Q Lite 的办法 |
| GL.iNet Mango | 约 40 g，只有 2.4 GHz [17]，处理器太弱 |
| Cudy TR3000 | 118×80×27.5 mm，160 g [18]。芯片与 GL-MT3000 相同，官方 OpenWrt 已支持，256 MB 版从 24.10.3 起。Q Lite 已支持，见[安装说明](install.md#cudy-tr3000) |

## 到手后的检查

先不装 Q Lite，单独测一天中继。

1. `uname -r` 记下内核版本。Pi OS 需要 `6.18.65` 或更新。
2. `iw list` 查看 `valid interface combinations`，要有一行同时允许 `managed` 和 `AP`。
3. 连接 5 GHz 上级并开热点，用 iperf3 分别测直连上级和经过中继的速度。
4. 连续运行 24 小时，记录掉线次数，以及能否自己恢复。
5. 关掉上级 Wi-Fi，确认热点还能连接、管理页面还能打开。再开启上级或让它换信道，确认能自己恢复。

中继稳定后再查 Q Lite 的条件：

```sh
cat /proc/sys/net/bridge/bridge-nf-call-iptables
command -v nft iptables ip ubus jsonfilter
. /etc/openwrt_release && echo "$DISTRIB_ARCH"
```

第一条应为 `0` 或文件不存在。安装脚本会识别 GL.iNet 设备和[机型表](devices.md)中的 OpenWrt 板号，并检查固件架构、防火墙、管理接口和剩余空间。能安装 Q Lite 并不保证单无线中继稳定。

## 来源

1. [raspberrypi/linux #7778](https://github.com/raspberrypi/linux/pull/7778)，以及对应标签和 OpenWrt 各分支的源码
2. [raspberry.tips：Zero 2 W 规格](https://raspberry.tips/en/raspberrypi-tutorials/raspberry-pi-zero-2-w-overview-specs)
3. [Raspberry Pi 论坛：单无线同时连接和开热点](https://forums.raspberrypi.com/viewtopic.php?t=372305)
4. [Electrical Flux：Pi 的加密性能](https://electricalflux.com/mcu-raspberry/optimize-ssh-client-raspberry-pi-performance)
5. [MikroTik 论坛：同一机箱内的两块无线](https://forum.mikrotik.com/t/two-ap-in-one-433/49800)
6. [The Pi Hut：MT7612U 网卡](https://thepihut.com/products/dual-band-usb-wifi-adapter-for-raspberry-pi-5ghz-2-4ghz-mt7612u)
7. [NanoPi Zero2](https://www.friendlyelec.com/index.php?route=product%2Fproduct&product_id=304)
8. [NanoPi R5C](https://www.friendlyelec.com/index.php?route=product%2Fproduct&product_id=290)
9. [NanoPi R28S](https://friendlyelec.com/index.php?product_id=320&route=product%2Fproduct)
10. [NanoPi R76S](https://www.friendlyelec.com/index.php?route=product%2Fproduct&product_id=308)
11. [R5C 文档](https://wiki.friendlyelec.com/wiki/index.php/NanoPi_R5C)
12. [OpenWrt 论坛：R5C 同时做客户端和热点](https://forum.openwrt.org/t/problems-when-trying-to-use-wifi-ap-and-sta/211156)
13. [CNX Software：R28S](https://www.cnx-software.com/2026/07/31/nanopi-r28s-a-tiny-dual-gbe-rockchip-rk3528a-wireless-sbc-and-router-with-a-usb-c-console-port/)
14. [CNX Software：R5C](https://www.cnx-software.com/2022/12/01/nanopi-r5c-mini-router-2-5gbe-m-2-wireless-module/)
15. [DietPi #7867：开发者在讨论中说明 AIC8800 没有主线驱动](https://github.com/MichaIng/DietPi/issues/7867)
16. [UniFi Travel Router 规格](https://techspecs.ui.com/unifi/wifi/utr)
17. [Independent Travel Cats：旅行路由器比较](https://independenttravelcats.com/best-travel-routers/)
18. [RouterMag：Cudy TR3000 规格](https://routermag.com/routers/cudy-tr3000/)
