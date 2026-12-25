# 安装与卸载

[返回首页](../README.md)

## 检查兼容性

- **MIPS** 需要 `mips_24kc`，且内核支持 Q Lite 使用的 nftables 规则。
- **ARM32** 支持 `arm_cortex-a7` 和 `arm_cortex-a7_*`，如 `arm_cortex-a7_neon-vfpv4`。以固件的 `DISTRIB_ARCH` 为准，即使芯片支持 64 位，也可能需要 ARM32 包。
- **ARM64** 需要 `aarch64_cortex-*` 或 `aarch64_generic`。
- **MIPSEL** 支持 `mipsel_24kc`，Opal（GL-SFT1200）也支持 `mips_siflower`。MIPSEL 为小端，不能与大端 MIPS 混用。
- **ARM 和 MIPSEL** 优先使用 nftables。脚本先检查 nftables 规则，失败时检查 iptables 的 filter 和 nat 表。不同固件的分流能力见[固件与分流](routing.md#固件与分流)。
- 在线安装需要 32 MiB 可用内存和 18 MiB 临时空间。安装前请检查剩余闪存。

如果只想先检查设备，在路由器上运行下面的命令。它不会下载程序包或修改当前配置。

```sh
curl -fsSL https://raw.githubusercontent.com/PVQQ/QLite/main/install.sh -o /tmp/qlite-install.sh && sh /tmp/qlite-install.sh --check
```

## Cudy TR3000

芯片与 GL-MT3000 相同，使用 ARM64 安装包。需要先刷入 OpenWrt，并带有 LuCI。Cudy 原厂固件不能安装。

**固件版本。** 推荐官方 OpenWrt 24.10.3 或更新的版本，从这一版起才有 256 MB 版和 128 MB `ubootmod` 版的固件。安装脚本不检查版本号，只检查型号、架构、防火墙、内存和空间等条件，所以较旧的固件（如 ImmortalWrt 23.05）也可能装上，但不保证能正常使用。

**闪存空间。** Q Lite 在这款机型上需要约 48 MiB。256 MB 版足够。128 MB 版的默认分区只有 64 MiB，放下系统后通常不够，需要改用 OpenWrt U-Boot 分区（型号带 `ubootmod`）。安装脚本会检查。

官方 OpenWrt 没有预装 UDP 接管所需的组件，请先安装：

| OpenWrt | 命令 |
|---|---|
| 25.12 及以后 | `apk update && apk add ip-full kmod-nft-tproxy` |
| 24.10、23.05 | `opkg update && opkg install ip-full kmod-nft-tproxy` |

不需要代理 UDP 时，也可以不安装，在 Q Lite 里关闭 UDP 接管。v0.4.0 缺少这些组件时只显示「防火墙启动失败」。

然后运行安装脚本。官方 OpenWrt 自带 `wget`，没有 `curl`：

```sh
wget -O /tmp/qlite-install.sh https://raw.githubusercontent.com/PVQQ/QLite/main/install.sh && sh /tmp/qlite-install.sh
```

离线安装时，请使用 `main` 分支的 [install.sh](https://raw.githubusercontent.com/PVQQ/QLite/main/install.sh) 和 `q-lite-arm64.tgz`。v0.4.0 发布页里的 `install.sh` 和 `.pyz` 还不认识这个型号。

通过安装脚本装上 v0.4.0 后，网页里的 **检查更新** 还不认识这个型号。升级到下一个版本时请重新运行安装命令，配置会保留。

## 功能档位

安装时根据 `/proc/meminfo` 的 `MemTotal` 选择档位。安装后可用内存的波动不会改变档位。无法读取总量时默认使用 Lite。

| 档位 | 系统可见总内存 | 可用闪存建议 | 功能 |
|---|---|---|---|
| Lite | 低于 192 MiB | 44 MiB | 多订阅、手动选择节点、DNS 分流、精简 Geosite |
| Full | 至少 192 MiB | 48 MiB | 另含节点测试、断线切换、定时更新、完整 Geosite 和自定义规则文件 |

两档共用同一架构的安装包。Lite 安装时跳过完整规则文件。可运行 `sh install.sh --check` 查看架构和档位。

## SSH 安装

连接路由器的 Wi-Fi 或网口，用 SSH 以 `root` 登录这台路由器。地址填写你平时打开管理后台用的局域网地址，去掉 `http://`、`https://` 和端口号。

不记得地址时，可以在当前连接的网络详情里找「路由器」或「默认网关」。如果路由器的管理地址由上级路由器分配，请在上级路由器的设备列表里确认它的地址。

```sh
curl -fsSL https://raw.githubusercontent.com/PVQQ/QLite/main/install.sh -o /tmp/qlite-install.sh && sh /tmp/qlite-install.sh
```

如果提示找不到 `curl`，改用 `wget`。

```sh
wget -O /tmp/qlite-install.sh https://raw.githubusercontent.com/PVQQ/QLite/main/install.sh && sh /tmp/qlite-install.sh
```

脚本会检查设备、下载安装包并校验 SHA-256。安装期间请保持供电，等到提示安装完成再刷新后台。安装本身不会开启代理。

**用 Wi-Fi 中继上网时**，保持路由模式，在「互联网」里选 [Repeater（WISP）](https://docs.gl-inet.com/router/en/4/interface_guide/internet_repeater/) 连接上级 Wi-Fi。让客户端连接这台路由器的局域网，并以它为默认网关。AP、WDS 或纯桥接模式下，客户端流量可能直接交给上级路由器，绕过 Q Lite。

## 离线安装

先检查路由器能否连接互联网、系统时间是否准确。若路由器无法访问 GitHub，请在电脑上下载 [当前安装脚本](https://github.com/PVQQ/QLite/releases/download/v0.4.0/install.sh)，再按固件架构下载下表中的一个安装包。将两个文件复制到路由器的 `/tmp` 目录，执行对应的命令。

| 架构 | 安装包 | 离线安装命令 |
|---|---|---|
| ARM32 机型 | [q-lite-arm32.tgz](https://github.com/PVQQ/QLite/releases/download/v0.4.0/q-lite-arm32.tgz) | `sh /tmp/install.sh --file /tmp/q-lite-arm32.tgz` |
| ARM64 机型 | [q-lite-arm64.tgz](https://github.com/PVQQ/QLite/releases/download/v0.4.0/q-lite-arm64.tgz) | `sh /tmp/install.sh --file /tmp/q-lite-arm64.tgz` |
| MIPS 机型 | [q-lite-mips.tgz](https://github.com/PVQQ/QLite/releases/download/v0.4.0/q-lite-mips.tgz) | `sh /tmp/install.sh --file /tmp/q-lite-mips.tgz` |
| MIPSEL 机型 | [q-lite-mipsel.tgz](https://github.com/PVQQ/QLite/releases/download/v0.4.0/q-lite-mipsel.tgz) | `sh /tmp/install.sh --file /tmp/q-lite-mipsel.tgz` |

也可以用装有 Python 和 OpenSSH 的电脑推送安装包。在[发布页](https://github.com/PVQQ/QLite/releases/tag/v0.4.0)下载对应架构的 `Q-Lite-ARM32.pyz`、`Q-Lite-ARM64.pyz`、`Q-Lite-MIPS.pyz` 或 `Q-Lite-MIPSEL.pyz`，将示例中的地址替换为路由器的局域网地址。去掉 `--check` 即可安装。

```sh
python3 Q-Lite-MIPS.pyz 192.168.8.1 --check
```

## 升级

建议先备份 `/etc/q-lite`，其中含订阅和密钥，请勿分享。

在 GL 管理页或 LuCI 打开 Q Lite，点击版本号旁的 **检查更新**，确认目标版本即可升级。请先保存修改。系统按本机架构下载并校验安装包，保留已保存的配置。代理原先开启时会短暂中断，升级后自动启动。完成后刷新页面。

升级期间请保持供电。关闭网页不会中断升级，重新打开可查看进行中的任务。若启动失败，安装器会尝试恢复原程序和运行状态。若空间不足，请先释放空间。

旧版首次升级或需要手动安装时，重新执行安装命令。手动安装后请刷新管理页，核对节点并重新启用代理。

## 卸载

卸载会删除 Q Lite 的配置和订阅。先备份，再在路由器上执行以下命令。

```sh
sh /usr/lib/q-lite/remove
```

[安装报错](troubleshooting.md#安装失败) · [小型中继设备调研](small-devices.md)
