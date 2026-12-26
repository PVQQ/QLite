# Q Lite

Q Lite 是一款轻量代理客户端，适用于 GL.iNet 路由器和运行 OpenWrt 的 [Cudy、TP-Link、小米、华硕、Linksys 等设备](docs/devices.md)。支持 VLESS、Trojan、VMess、Shadowsocks 和 Hysteria2，多订阅管理和 DNS 分流。

装在路由器上，连上它的手机、电脑和电视就不用各自装代理软件。默认大陆网站直连，其他网站走你的节点。所有设置都在路由器后台完成，用手机也能操作。

<p>
<img src="docs/images/general.png" width="391" align="top" alt="常规页：运行状态、流量分流、当前节点和自动切换">
<img src="docs/images/nodes.png" width="391" align="top" alt="节点页：节点列表、测试耗时和切换按钮">
</p>

截图为 v0.6.1 在 [Full 档](docs/install.md#功能档位)的 **常规** 和 **节点** 页，节点和地址都是示例。各项设置见[设置说明](#设置说明)。

[下载 v0.6.0](https://github.com/PVQQ/QLite/releases/tag/v0.6.0) · [一键安装](#通过-ssh-一键安装) · [设置说明](#设置说明) · [安装与卸载](docs/install.md) · [节点与订阅](docs/nodes.md) · [分流与 DNS](docs/routing.md) · [故障排查](docs/troubleshooting.md)

安装后可在版本号旁[检查更新并升级](docs/install.md#升级)。

## 核心与规则

<!-- core-geo -->
**Xray-core v26.12.22** 随 Q Lite 升级。当前源码使用 [MetaCubeX GEO 快照](rules/README.md)（2026-12-26 UTC）。
<!-- /core-geo -->

Lite 和 Full 均可[手动更新 GEO](docs/routing.md#geo-规则更新)。Full 还可每天、每 3 天或每周自动更新，默认关闭。

## 机型与安装包

安装脚本按固件架构自动选包，支持 ARM32、ARM64、MIPS 和 MIPSEL。安装前可先[检查兼容性](docs/install.md#检查兼容性)。

### OpenWrt 路由器

[完整机型表和硬件版本](docs/devices.md) · [安装条件和 UDP 组件](docs/install.md#openwrt-路由器)

| 架构 | 部分机型 |
|---|---|
| ARM64 | Cudy TR3000、WR3000U/E/H/P/S、WBR3000UAX、M3000，TP-Link TL-XDR4288/6086/6088、TL-XTR8488，小米 AX3000T、Redmi AX6000，华硕 TUF-AX6000，OpenWrt One、NanoPi R4S/R5S/R6S |
| MIPSEL | TP-Link ER605 v2、Redmi AC2100、Ubiquiti EdgeRouter X |
| ARM32 | Linksys EA8300、MR8300、MR9000 |

需要带 LuCI 的 OpenWrt。不同硬件版本和分区的可用空间差异很大，请按板号核对。离线安装工具和网页升级器也会检查板号和架构。

### GL.iNet 路由器

其他 GL.iNet 机型也可运行安装脚本的 `--check` 检查。

| 型号 | 产品名 | 架构 | 安装包 |
|---|---|---|---|
| GL-A1300 | Slate Plus | ARM32 | `q-lite-arm32.tgz` |
| GL-AX1800 | Flint | ARM32 | `q-lite-arm32.tgz` |
| GL-AXT1800 | Slate AX | ARM32 | `q-lite-arm32.tgz` |
| GL-BE10000 | Slate 7 Pro | ARM64 | `q-lite-arm64.tgz` |
| GL-BE3600 | Slate 7 | ARM64 | `q-lite-arm64.tgz` |
| GL-BE6500 | Flint 3e | ARM64 | `q-lite-arm64.tgz` |
| GL-BE9300 | Flint 3 | ARM64 | `q-lite-arm64.tgz` |
| GL-E5800 | Mudi 7 | ARM64 | `q-lite-arm64.tgz` |
| GL-MT3000 | Beryl AX | ARM64 | `q-lite-arm64.tgz` |
| GL-MT3600BE | Beryl 7 | ARM64 | `q-lite-arm64.tgz` |
| GL-MT6000 | Flint 2 | ARM64 | `q-lite-arm64.tgz` |
| GL-X2000 | Spitz Plus | ARM64 | `q-lite-arm64.tgz` |
| GL-X3000 | Spitz AX | ARM64 | `q-lite-arm64.tgz` |
| GL-XE3000 | Puli AX | ARM64 | `q-lite-arm64.tgz` |
| GL-AR750S | Slate | MIPS | `q-lite-mips.tgz` |
| GL-E750 | Mudi | MIPS | `q-lite-mips.tgz` |
| GL-E750V2 | Mudi V2 | MIPS | `q-lite-mips.tgz` |
| GL-XE300 | Puli | MIPS | `q-lite-mips.tgz` |
| GL-MG1300 | Mango 2 | MIPSEL | `q-lite-mipsel.tgz` |
| GL-SFT1200 | Opal | MIPSEL | `q-lite-mipsel.tgz` |

安装时根据系统总内存自动选择[功能档位](docs/install.md#功能档位)，同一架构的设备共用一个安装包。

## 通过 SSH 一键安装

用 `root` 登录路由器，执行以下命令。升级前请先备份 `/etc/q-lite`，备份含订阅和密钥。

```sh
curl -fsSL https://raw.githubusercontent.com/PVQQ/QLite/main/install.sh -o /tmp/qlite-install.sh && sh /tmp/qlite-install.sh
```

如果提示找不到 `curl`，请用 [wget 安装](docs/install.md#ssh-安装)。

1. 刷新路由器后台，打开 **APPLICATIONS → Q Lite** 或 **LuCI → 服务 → Q Lite**。
2. 在 **常规** 选择分流模式，点 **添加订阅** 导入 HTTPS 地址，或手动添加节点。
3. 选好节点，打开 **启用 Q Lite**，等状态变为「运行中」。

新安装默认使用 [IPv6 自动检测](docs/routing.md#ipv6)。固件和节点支持时，走代理的域名也能同时解析 IPv4 和 IPv6。升级保留原设置。若常规页出现 **IPv6 未受保护**，IPv4 仍由 Q Lite 接管，但 IPv6 可能绕过代理，请先关闭路由器的局域网 IPv6。请勿同时启用其他透明代理。

## 设置说明

标有 **Full** 的设置需要至少 192 MiB 内存，见[功能档位](docs/install.md#功能档位)。升级保留原有设置。默认只接管 `lan`，访客网需要手动选入。

**启用** 开关立即生效，其他设置改完要点 **应用**。换节点时，Full 可以直接点节点旁的 **使用**，Lite 选好后点 **应用**。

### 常规

| 设置 | 作用 |
|---|---|
| 启用 Q Lite | 打开后接管局域网流量，关闭后恢复直连 |
| 流量分流 | **绕过大陆**：大陆网站直连，其余走节点，适合大多数人<br>**全局代理**：公网流量都走节点<br>**自定义**：只按自己的列表分流，列表以外的走代理还是直连由 **其他域名和 IP** 决定，默认走代理 |
| 例外规则 | 指定哪些网站始终直连或始终走代理，全局代理模式下没有这一项。Lite 只在自定义模式提供，叫 **直连域名** 和 **代理域名**，只能填域名 |
| 网络与设备分流 · **Full** | 指定接管的局域网，按设备 IP、网段或 MAC 选择直连、全局代理或跟随路由器。多局域网和设备规则需要 nftables |
| 节点断线时自动切换 · **Full** | 连续 3 次失败后尝试备用节点，原节点恢复稳定后自动切回。可指定备用分组并优先选择低延迟节点。默认关闭 |
| 开机自动运行 | 路由器重启后自动启动，可以设置延迟秒数。默认关闭，不打开的话重启后不走代理 |

### 例外规则和订阅

<p>
<img src="docs/images/rules.png" width="391" align="top" alt="例外规则：我的直连和我的代理">
<img src="docs/images/subscription.png" width="391" align="top" alt="管理订阅：分组、名称和订阅地址">
</p>

- **例外规则**：每行一条，可以填域名、IP 段、`geosite:` 分类或 `geoip:` 分类。同时写进两个列表时，代理优先。
- **添加订阅**：在 **节点** 页填入 HTTPS 订阅地址。导入后会显示跳过的节点数量和原因，见[支持的协议](docs/nodes.md#支持的协议)。
- **单条链接**：在 **节点** 页的 **分组** 里选 **手动**，粘贴链接后点 **导入**。**手动添加** 用来逐项填写参数，只适用于 VLESS + REALITY + Vision。
- **全部测试 · Full**：逐个节点访问 Google 并显示耗时，不影响正在使用的连接。

### DNS 与 GEO

<p>
<img src="docs/images/network.png" width="391" align="top" alt="DNS、UDP、QUIC 和 IPv6 设置">
<img src="docs/images/geo.png" width="391" align="top" alt="Geo 规则库和自动更新设置">
</p>

| 设置 | 作用 |
|---|---|
| 直连 DNS、代理 DNS | 分别解析直连网站和走代理的网站，一般不用改 |
| 通过 TPROXY 接管 UDP | 让 UDP 也按规则分流。关闭后会拦截 QUIC（例外见下文），其他 UDP（DNS 除外）直连 |
| 代理 DNS 只用 TCP | 平时不用打开，解析变慢时再试 |
| 允许 QUIC | 建议关闭，浏览器会改用更省 CPU 的 TCP |
| 局域网 IPv6 | 新装默认[自动](docs/routing.md#ipv6)，根据防火墙和节点的实际能力处理。也可选择禁止、与 IPv4 一样分流或直连 |
| Geo 规则库 | 判断哪些网站和 IP 属于大陆。点 **手动更新 GEO** 下载新规则，再点 **应用** 生效 |
| 自定义规则文件 · **Full** | 换成自己的 Geosite 和 GeoIP 文件，一般不用填 |
| 下载方式 | 更新订阅和规则时走代理还是直连，一般用自动 |
| 自动更新 · **Full** | 定时更新订阅和规则，默认关闭 |

QUIC 的例外：Full 在 **绕过大陆** 模式下，由内核直接转发的大陆 QUIC 始终放行，与 **接管 UDP** 和 **允许 QUIC** 的设置无关。固件没有 `nft`，或「我的代理」里有域名或 Geosite 分类时，没有这个例外。见[固件与分流](docs/routing.md#固件与分流)。

### 设备分流与诊断

<p>
<img src="docs/images/clients.png" width="391" align="top" alt="按设备地址设置直连、全局代理或跟随路由器">
<img src="docs/images/diagnostics.png" width="391" align="top" alt="查看固件、内存、可用空间、UDP 组件和已接管接口">
</p>

- **常规 → 网络与设备分流**（Full）可让电视直连、电脑走代理。规则自上而下匹配，见[配置示例](docs/routing.md#网络与设备分流)。
- **诊断 → 设备诊断** 可查看固件、空间和实际接管状态。连不上时先在 **常规** 点 **检测 Google**，再到 **诊断** 检测 DNS、查看日志。见[故障排查](docs/troubleshooting.md)。
- **诊断 → 备份与恢复** 可导出已保存的配置。建议通过 HTTPS 打开后台并使用[加密备份](docs/install.md#备份与恢复)。请勿把备份当成日志分享。

[从源码构建](docs/build.md) · [第三方组件与许可](NOTICE)
