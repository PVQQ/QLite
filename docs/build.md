# 构建与发布

用 Python 3.12 和 Go 1.27.5 在源码目录构建。脚本下载固定版本的 Xray-core 源码，校验 SHA-256，将 `app/proxyman/inbound/worker.go` 中的 UDP 接收队列上限改为 64 KiB，再分别编译为 MIPS（大端软浮点）、MIPSEL（小端软浮点，`GOARCH=mipsle`）、ARM32（ARMv7，GOARM=7）和 ARM64 程序。编译结果须与源码中记录的校验值一致。用 `--platform mips`、`--platform mipsel`、`--platform arm32` 或 `--platform arm64` 可以只构建一个安装包。修改后的源文件和 MPL 许可随安装包提供。

有本地源码压缩包时，用 `python3 scripts/build.py --xray-source /path/to/source.tar.gz`。源码版本和各平台的校验值见 [scripts/core.py](../scripts/core.py)。

```sh
sh scripts/check.sh
python3 scripts/build.py
```

每个平台生成一份路由器安装包（如 `build/q-lite-mipsel.tgz`）和一份推送工具（如 `build/Q-Lite-MIPSEL.pyz`）。推送工具 适合从已安装 Python 和 OpenSSH 的电脑离线推送。请在命令里明确填写路由器的局域网 IPv4 地址。运行 `python3 build/Q-Lite-MIPS.pyz 路由器地址 --check` 只检查设备，去掉 `--check` 安装。SSH 端口有改动时加上 `--port 端口号`。

安装 Playwright 和 Chromium 后，可以运行 `python3 tests/view.py`。测试读取构建好的 GL 管理页面，用模拟接口检查三种语言、英文回退、分组管理和应用反馈。

`tests/network6.py` 用网络命名空间搭出客户端、路由器、节点和外网，运行真实的服务脚本与 Xray，检查 IPv6 的各种设置和固件条件。它会写入系统目录，只能在可以随时丢弃的 Linux 虚拟机里以 root 运行，用法见文件开头。CI 会自动运行。

## 单独修复一键安装

`scripts/pin.py` 将 `scripts/preflight.sh` 和 `scripts/install.sh` 写入仓库根目录的安装脚本。修复当前版本的安装逻辑时，先把该平台已发布的原包放到 `build` 目录，核对它与线上脚本的 SHA-256 一致，再用同一标签和 `--platform` 重新生成脚本。其他平台会保留线上脚本里的地址和校验值。提交前确认下载地址和校验值都没变。发布页的历史附件和离线安装器不会随之更新。

## 发布

先在 `scripts/build.py` 的 `VERSIONS` 里更新要发布的平台，保留根目录安装脚本当前的下载地址。使用 `python3 scripts/build.py --release` 构建候选包。脚本先从 MetaCubeX 的 latest 同步三份规则，核对 GitHub 资产摘要和上游 SHA-256，检查下载期间版本是否变化，再更新首页的核心版本、规则日期和 [规则清单](../rules/README.md)。核心版本来自构建脚本，`-udp64` 表示 Q Lite 的 UDP 入站队列补丁。普通构建沿用仓库快照。

将更新后的 `README.md` 和 `rules/` 随版本改动一起提交。正式发布时，工作流用 `python3 scripts/sync_geo.py --check` 离线校验已提交的文件、摘要和文档，再核对安装包 SHA-256。上游滚动发布不影响已测试的候选包。候选构建可通过 `GH_TOKEN` 提高 GitHub API 限额，令牌仅用于读取 MetaCubeX 的发布元数据。

四个平台共用安装逻辑。共同改动请统一版本并一起发布。工作流输入为 `mips_sha256`、`mipsel_sha256`、`arm32_sha256`、`arm64_sha256`，不发布的平台留空。只有包含 MIPS 的版本会标为 Latest。

`tests/e750.py` 比较当前防火墙脚本和 v0.1.3 在 E750 上生成的规则，有差异就失败。确实要改 E750 的规则时，在发布并验证后用新脚本替换 `tests/e750-v0.1.3.sh`，并改掉文件名和说明里的版本。

使用与工作流相同的 Go 和 Python 版本，在待发布的提交上构建、测试并记下安装包的 SHA-256。先在 `build` 目录单独生成候选安装脚本。下面以 ARM64 为例，多平台一起发布时重复 `--platform`。

```sh
tag="v$(python3 -c "from scripts.build import VERSIONS; print(VERSIONS['arm64'])")"
python3 scripts/pin.py "$tag" --platform arm64 --owner "$GITHUB_REPOSITORY_OWNER" --output build/install.sh
sha256sum build/q-lite-arm64.tgz
```

在 GitHub 创建指向这个 `main` 提交的发行草稿。运行 **Publish installation files**，填入标签和刚验证的 SHA-256，不发布的平台留空。草稿里不能有附件，工作流中途失败后要先删掉已上传的附件再重新运行。工作流核对标签、草稿目标和构建结果后，上传安装包、离线工具、对应的安装脚本、源码和校验文件。此时主分支的一键安装仍使用原版本。

发行版公开后，从 Release 附件下载 `install.sh` 和本次发布的 `.tgz` 安装包，在本地与上面的文件逐字节比对。核对通过后，把下载的 `.tgz` 放进最新 `main` 的 `build` 目录，用同一标签和 `--platform` 运行 `scripts/pin.py`，更新仓库根目录的 `install.sh`。不要直接复制发布的 `install.sh`，它记录的是构建当时其他平台的版本，可能让那个平台降级。更新 README 的在线版本说明，运行 `sh scripts/check.sh`，单独提交这次切换。不要覆盖旧版附件。
