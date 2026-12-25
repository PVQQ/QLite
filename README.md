# Q Lite

适用于 GL.iNet 路由器的轻量代理客户端。支持 VLESS + REALITY + Vision、多订阅管理和 DNS 分流。

[下载 v0.4.0](https://github.com/PVQQ/QLite/releases/tag/v0.4.0) · [一键安装](#通过-ssh-一键安装) · [安装与卸载](docs/install.md) · [节点与订阅](docs/nodes.md) · [分流与 DNS](docs/routing.md) · [故障排查](docs/troubleshooting.md)

安装后可在版本号旁[检查更新并升级](docs/install.md#升级)。

## 核心与规则

<!-- core-geo -->
**Xray-core v26.11.9-udp64** 随 Q Lite 升级。当前源码使用 [MetaCubeX GEO 快照](rules/README.md)（2026-12-24 UTC）。
<!-- /core-geo -->

Lite 和 Full 均可[手动更新 GEO](docs/routing.md#geo-规则更新)。Full 还可每天、每 3 天或每周自动更新，默认关闭。

## 机型与安装包

安装脚本按固件架构自动选包，支持 ARM32、ARM64、MIPS 和 MIPSEL。其他 GL.iNet 机型也可先[检查兼容性](docs/install.md#检查兼容性)。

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
| [Cudy TR3000](docs/install.md#cudy-tr3000) | 需要 OpenWrt | ARM64 | `q-lite-arm64.tgz` |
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

1. 刷新路由器后台，打开 **APPLICATIONS → Q Lite** 或 **LuCI → 服务 → Q Lite**。
2. 在 **常规** 选择分流模式，点 **添加订阅** 导入 HTTPS 地址，或手动添加节点。
3. 选好节点，打开 **启用 Q Lite**，等状态变为「运行中」。

v0.4.0 只接管局域网 IPv4，IPv6 可能直连。之后的版本默认禁止局域网 IPv6，也可以[改为分流或直连](docs/routing.md#ipv6)。请勿同时启用其他透明代理。

[从源码构建](docs/build.md) · [第三方组件与许可](NOTICE)
