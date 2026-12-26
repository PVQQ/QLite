# 安装与卸载

[返回首页](../README.md)

## 检查兼容性

- **MIPS** 需要 `mips_24kc`，且内核支持 Q Lite 使用的 nftables 规则。
- **ARM32** 支持 `arm_cortex-a7` 和 `arm_cortex-a7_*`，如 `arm_cortex-a7_neon-vfpv4`。以固件的 `DISTRIB_ARCH` 为准，即使芯片支持 64 位，也可能需要 ARM32 包。
- **ARM64** 需要 `aarch64_cortex-*` 或 `aarch64_generic`。
- **MIPSEL** 支持 `mipsel_24kc`，Opal（GL-SFT1200）也支持 `mips_siflower`。MIPSEL 为小端，不能与大端 MIPS 混用。
- **ARM 和 MIPSEL** 优先使用 nftables。脚本先检查 nftables 规则，失败时检查 iptables 的 filter 和 nat 表。不同固件的分流能力见[固件与分流](routing.md#固件与分流)。
- 在线安装需要 18 MiB 临时空间。若 `/tmp` 挂载为 tmpfs 或 ramfs，需要 41 MiB 可用内存（解包预留 24 MiB，下载包最多 17 MiB），其他情况需要 32 MiB。用电脑上的 `.pyz` 流式推送只要求 24 MiB 可用内存。

如果只想先检查设备，在路由器上运行下面的命令。它不会下载程序包或修改当前配置。

```sh
curl -fsSL https://raw.githubusercontent.com/PVQQ/QLite/main/install.sh -o /tmp/qlite-install.sh && sh /tmp/qlite-install.sh --check
```

## OpenWrt 路由器

在 [OpenWrt 机型表](devices.md) 中按 `cat /tmp/sysinfo/board_name` 的结果查找机型和安装包。需要已经装好 OpenWrt 和 LuCI，并让局域网设备通过这台路由器上网。Cudy、TP-Link 等品牌的原厂固件不在支持范围内。

请先检查可用空间和固件组件。没有 `curl` 时用下面的命令。

```sh
wget -O /tmp/qlite-install.sh https://raw.githubusercontent.com/PVQQ/QLite/main/install.sh && sh /tmp/qlite-install.sh --check
```

检查通过后，运行 `sh /tmp/qlite-install.sh` 安装。若要[离线安装](#离线安装)，请同时下载同一版本的脚本和安装包，或使用对应架构的 `.pyz`。新增机型请使用 v0.5.1 或更新的版本。旧版内置的升级器如果无法识别板号，可重新执行安装命令，配置会保留。

### UDP 接管

使用 nftables 时，接管 UDP 还需要 `ip-full` 和 `kmod-nft-tproxy`。如果缺少这两个组件，请按固件版本安装，或在 Q Lite 中关闭 UDP 接管。

| OpenWrt | 命令 |
|---|---|
| 25.12 | `apk update && apk add ip-full kmod-nft-tproxy` |
| 24.10、23.05 | `opkg update && opkg install ip-full kmod-nft-tproxy` |

### Cudy TR3000

TR3000 用 ARM64 包。推荐官方 OpenWrt 24.10.3 或更新版本，从这一版起有 256 MB 版和 128 MB `ubootmod` 版的固件。128 MB 版的默认分区只有 64 MiB，装完系统后通常不够。请先运行上面的检查命令，安装器不会改动分区。

## 功能档位

安装时根据 `/proc/meminfo` 的 `MemTotal` 选择档位。安装后可用内存的波动不会改变档位。无法读取总量时默认使用 Lite。

| 档位 | 系统可见总内存 | 可用闪存建议 | 功能 |
|---|---|---|---|
| Lite | 低于 192 MiB | 44 MiB | 多订阅、手动选择节点、DNS 分流、IPv6 自动检测、诊断、备份恢复、精简 Geosite |
| Full | 至少 192 MiB | 48 MiB | 另含多 LAN、设备分流、节点测试、断线切换、定时更新、完整 Geosite 和自定义规则文件 |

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

脚本会检查设备、下载安装包并校验 SHA-256。安装期间请保持供电，等到提示安装完成再刷新后台。首次安装不会开启代理。覆盖升级会保留升级前的开关状态。

**用 Wi-Fi 中继上网时**，保持路由模式，在「互联网」里选 [Repeater（WISP）](https://docs.gl-inet.com/router/en/4/interface_guide/internet_repeater/) 连接上级 Wi-Fi。让客户端连接这台路由器的局域网，并以它为默认网关。AP、WDS 或纯桥接模式下，客户端流量可能直接交给上级路由器，绕过 Q Lite。

## 离线安装

先检查路由器能否连接互联网、系统时间是否准确。若路由器无法访问 GitHub，请在电脑上下载 [当前安装脚本](https://github.com/PVQQ/QLite/releases/download/v0.6.0/install.sh)，再按固件架构下载下表中的一个安装包。将两个文件复制到路由器的 `/tmp` 目录，执行对应的命令。

| 架构 | 安装包 | 离线安装命令 |
|---|---|---|
| ARM32 机型 | [q-lite-arm32.tgz](https://github.com/PVQQ/QLite/releases/download/v0.6.0/q-lite-arm32.tgz) | `sh /tmp/install.sh --file /tmp/q-lite-arm32.tgz` |
| ARM64 机型 | [q-lite-arm64.tgz](https://github.com/PVQQ/QLite/releases/download/v0.6.0/q-lite-arm64.tgz) | `sh /tmp/install.sh --file /tmp/q-lite-arm64.tgz` |
| MIPS 机型 | [q-lite-mips.tgz](https://github.com/PVQQ/QLite/releases/download/v0.6.0/q-lite-mips.tgz) | `sh /tmp/install.sh --file /tmp/q-lite-mips.tgz` |
| MIPSEL 机型 | [q-lite-mipsel.tgz](https://github.com/PVQQ/QLite/releases/download/v0.6.0/q-lite-mipsel.tgz) | `sh /tmp/install.sh --file /tmp/q-lite-mipsel.tgz` |

也可以用装有 Python 和 OpenSSH 的电脑推送安装包。在[发布页](https://github.com/PVQQ/QLite/releases/tag/v0.6.0)下载对应架构的 `Q-Lite-ARM32.pyz`、`Q-Lite-ARM64.pyz`、`Q-Lite-MIPS.pyz` 或 `Q-Lite-MIPSEL.pyz`，将示例中的地址替换为路由器的局域网地址。去掉 `--check` 即可安装。

```sh
python3 Q-Lite-MIPS.pyz 192.168.8.1 --check
```

## 升级

建议先备份 `/etc/q-lite`，其中含订阅和密钥，请勿分享。

在 GL 管理页或 LuCI 打开 Q Lite，点击版本号旁的 **检查更新**，确认目标版本即可升级。请先保存修改。系统按本机架构下载并校验安装包，保留已保存的配置。代理原先开启时会短暂中断，升级后自动启动。完成后刷新页面。

升级期间请保持供电。关闭网页不会中断升级，重新打开可查看进行中的任务。旧版网页无法升级时，可重新执行 SSH 安装命令或使用离线工具。一次只用一个入口。

v0.6.1 的 Lite 和 Full 在首次安装时默认使用 IPv6 自动检测。升级或恢复备份不会覆盖已有的 IPv6 选择。要启用双栈，请在 **DNS 与 GEO → 局域网 IPv6** 选择 **自动** 并应用，再到常规页查看[实际状态](troubleshooting.md#ipv6-没有按设置工作)。

从 v0.5.1 升级时，原网页升级器仍使用旧版下载前检查。内存紧张的设备建议从电脑推送。新版安装器在替换文件前保留旧程序，注册失败或启动失败会尝试恢复原程序和运行状态。完成后刷新管理页，核对版本号和运行状态。升级中断电无法保证自动恢复。

## 备份与恢复

Lite 和 Full 均可在 **诊断 → 备份与恢复** 操作。只备份已保存的设置、节点和订阅，含密钥及开机启动设置。下载的 GEO 文件、临时备用节点和日志不随配置迁移。

1. 应用要保留的修改。用 HTTPS 或 localhost 打开管理页，选择 **加密备份文件**，两次输入至少 10 个字符的密码，再点 **下载备份**。浏览器用 Web Crypto 在本地处理加密和解密（PBKDF2-SHA256、AES-256-GCM）。密码不发给路由器，丢失后无法找回。
2. 普通 HTTP 局域网页面只能使用明文文件。请在可信连接上操作，妥善保存 JSON 文件，不要上传到问题反馈区。文件加密只保护下载的副本。
3. 恢复前先备份目标设备、关闭 Q Lite。选择 JSON 文件，按提示输入密码，再点 **从文件恢复**。确认后会覆盖当前配置和开机启动选项，本次保持关闭。检查接口名、节点、IPv6 和规则来源后再启用。
4. 配置内容最多 4 MiB。目标设备必须支持备份使用的功能和协议。恢复后使用内置 GEO，若规则依赖内置库没有的分类，请在原设备暂时移除这些条目后重新导出，再在目标设备更新自定义规则并补回条目。

若提示文件无效，先核对密码、档位和规则分类。上传中断时，下一次上传会替换残留的临时数据。超过 10 分钟的残留数据会在下次处理控制请求时清理。

## 卸载

卸载会删除 Q Lite 的配置和订阅。先备份，再在路由器上执行以下命令。

```sh
sh /usr/lib/q-lite/remove
```

[安装报错](troubleshooting.md#安装失败) · [小型中继设备调研](small-devices.md)
