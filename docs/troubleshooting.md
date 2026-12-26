# 故障排查

[返回首页](../README.md)

## 先看设备诊断

打开 **诊断 → 设备诊断**，按需刷新。这里显示型号、板号、固件、架构、档位、内存、闪存、临时空间、防火墙、UDP 组件和接口。逻辑接口名为候选项，实际接管以运行状态和接口列表为准。设备检查不需要访问外网。

- **找不到选定的局域网**。逐个核对逻辑接口名与 IPv4 地址。接口不能重复指向同一设备，不能把上联当作访客网。先留空退回 `lan`，确认正常后逐项添加。
- **设备分流无法启动**。检查 nftables 和 UDP 组件，先停用 UDP 接管排查。访客网无法连接时也要检查区域防火墙，见[网络与设备分流](routing.md#网络与设备分流)。
- **运行中断**。Q Lite 会检查 IPv4 和 IPv6 的 UDP 策略路由并尝试补回丢失的规则。核心意外退出后会分别等待 1、2、4 秒尝试恢复。5 分钟内反复失败时停止重试。若切换中断后持续显示忙，先停止服务再重新启用。
- **自动切换没有发生**。查看最近一次记录。没有上游路由时先排查中继或宽带，有路由但找不到可用节点时检查备用分组和节点测试结果。手动测试和升级占用资源时，自动探测会跳过本轮。

## 安装失败

遇到 `Q ERROR model` 时，请在[机型表](devices.md)核对 `/tmp/sysinfo/board_name` 和 `/etc/openwrt_release` 中的 `DISTRIB_TARGET`。同名设备的不同版本可能使用不同的芯片和分区。GL.iNet 还可查看 `/tmp/sysinfo/model`。`Q ERROR luci` 表示缺少可用的管理界面，官方 OpenWrt 请先安装 LuCI。

遇到 `Q ERROR arch` 时，查看 `/etc/openwrt_release` 中的 `DISTRIB_ARCH`。ARM32 仅支持 Cortex-A7 固件。`mipsel_24kc` 和 Opal 的 `mips_siflower` 使用 MIPSEL 包。可用空间以 `df -k /usr/lib` 为准。扩容后仍要符合板号和固件要求。

`Q ERROR nft` 或 `Q ERROR iptables` 表示防火墙检查未通过。安装检查不修改防火墙规则。UDP 接管还需要固件支持 TPROXY。

出现 `Q ERROR sha256` 时，重新下载同一版本的两个文件，保留校验。`Q ERROR flash`、`Q ERROR ram` 和 `Q ERROR tmp` 分别表示闪存、内存和临时空间不足。脚本会列出可用量（`available`）和最低要求（`required`），单位为 KiB。

### 注册菜单和服务失败

当前脚本只在需要时启动或重载 rpcd。出现 `rpcd-reload` 表示启动或重载失败，`rpcd-register` 表示等待 30 次仍未找到接口，`rpcd-state` 表示接口已注册但没能返回版本。`Q ROLLBACK` 表示原程序文件已恢复，`Q RESTORED` 表示原服务也已恢复。刷新管理页，核对版本和运行状态。若提示 `Q ERROR restore`，保留提示中的备份目录，暂时不要重装。

在路由器上用下面的命令查看版本。只分享版本号或报错，完整状态中有节点信息。

```sh
ubus -t 15 call q-lite state | jsonfilter -e '@.version'
```

## 恢复配置失败

先停用代理，确认文件由 Q Lite 导出，核对密码、功能档位、协议与 GEO 分类。若原配置已经损坏，导致管理页无法读取状态，先通过 SSH 停止 Q Lite，并将 `/etc/q-lite/state.json` 移至私有目录留档。刷新管理页后，再按[备份与恢复](install.md#备份与恢复)操作。原文件含密钥，请勿公开。

## 网页打不开时

1. **常规 → 检测 Google** 通过当前节点访问 Google。HTTP 204 表示请求成功，总耗时包括建立连接、HTTPS 握手和等待响应。这里的 TLS 版本属于这次网站连接。**诊断 → 检测 DNS** 通过 Q Lite 查询 `www.google.com`，显示一个 IPv4 地址、记录数和耗时，查询可能命中缓存。两项都成功也无法排除局域网丢包。
2. 在 **诊断** 下载一份日志，重现故障后再下载一份。两次之间不要切换节点或重启服务，以免端口计数清零。报告里有最近的操作和服务事件，不含订阅、地址、UUID 和浏览记录。只在路由器内存中保存最近的事件。
3. 对比两次的 `udp_proxy` 和 `udp_dns` 中的 `drops`。前者对应透明代理，后者对应 DNS。`RcvbufErrors` 是整台路由器的 UDP 接收缓冲区溢出次数，其他进程也会计入。计数不等于网页失败率。

也可以把 [compare.html](../tools/compare.html) 下载到电脑，用浏览器打开，选中同一台路由器测速前后的两份日志。页面会按时间排序，显示各项计数增加了多少。文件只在本地读取。服务重启、计数回落或设置不同时，请重新采集。

**指纹。** `android`、`360` 不支持 TLS 1.3，`random`、`randomized` 可能抽到无法连接的指纹，这四种会改用 `chrome` 连接。`ios`、`edge`、`qq` 保持不变，但新版 REALITY 服务端会拒绝，连不上时请改用 `chrome`。

## UDP 接管失败

- 接管 UDP 需要 TPROXY 模块和完整的 `ip` 命令。缺少时会显示提示，请安装 `ip-full` 和 `kmod-nft-tproxy`（旧固件用 `iptables-mod-tproxy`），或关闭 UDP 接管。安装命令见 [UDP 接管](install.md#udp-接管)。
- 如果固件让网桥流量也经过 iptables，TPROXY 收不到 UDP。这时 Q Lite 不会启动，运行中才出现时会停止，并提示运行 `sysctl -w net.bridge.bridge-nf-call-iptables=0`。这项设置重启后会还原，要长期生效请写入 `/etc/sysctl.conf`。如果仍然提示，再运行 `echo 0 > /sys/class/net/br-lan/bridge/nf_call_iptables`。有些固件的硬件加速会用到它，改完请确认网速正常，或者改为关闭 UDP 接管。

## IPv6 没有按设置工作

**常规** 页面的 IPv6 一栏显示实际状态，括号里是诊断日志中 `ipv6_rules` 的值。

- **受限，节点 IPv6 检测未通过**（`node`）。走代理的域名暂时只解析 IPv4，内核转发的大陆 IPv6 不受影响。请检查节点到 `[2606:4700:4700::1111]:53` 的 TCP 连通性，或换节点测试。约每 5 分钟复查，恢复后重新启用双栈。
- **已接管 TCP，禁止 UDP**（`tcp`）。没有开启 UDP 接管，或固件缺少 IPv6 的 TPROXY 模块。
- **已禁止，IPv6 代理不可用**（`block`）。固件没有 `nft`，或缺少 IPv6 的 NAT、FIB 模块。网桥流量经过 ip6tables 时也会这样，可以运行 `sysctl -w net.bridge.bridge-nf-call-ip6tables=0` 后重启 Q Lite。如果没有变化，再运行 `echo 0 > /sys/class/net/br-lan/bridge/nf_call_ip6tables`。有些固件的硬件加速会用到它，改完请确认网速正常。
- **路由器未启用 IPv6**（`off`）。系统没有启用 IPv6 协议栈。IPv4 不受影响。
- **未受保护**（`unprotected`）。IPv4 仍由 Q Lite 接管。IPv6 防火墙规则未能建立，流量可能绕过代理。请先在路由器上关闭局域网 IPv6，再检查 nftables 或 ip6tables。仅关闭浏览器的 IPv6 解析无法阻止设备用缓存地址连接。
- **正在等待 IPv6 规则生效**（`none`）。初始化或防火墙重载期间可能短暂出现，稍后刷新设备诊断。

检查双栈时，请选一个确定走代理且有 A、AAAA 记录的域名。通过路由器的 DNS 分别查询两种记录，再从客户端分别测试 IPv4 和 IPv6 连接。确认客户端有可用的 IPv6 地址和路由，且没有用浏览器的加密 DNS 绕过 Q Lite。若升级后仍为「禁止」，请手动改为「自动」并应用。

## 检查丢包

需要从客户端对照时，可以在接入这台路由器的电脑上使用 [qlite_probe.py](../scripts/qlite_probe.py)。脚本通过 SSH 只读采集整机计数。普通测试会查询公共域名、访问 Google 和 Cloudflare，并在启用 UDP 代理时向 Cloudflare 发起 STUN 请求。第二次用 `--load`，看到提示后在浏览器中测速。报告在 Mac 的「下载」文件夹，其他系统保存在当前目录，完成时会显示完整路径。

```sh
python3 qlite_probe.py
python3 qlite_probe.py --load
```
