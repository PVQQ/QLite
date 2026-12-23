使用 [MetaCubeX/meta-rules-dat](https://github.com/MetaCubeX/meta-rules-dat) 的数据，授权见 META-LICENSE。构建安装包时只将原文件重命名，不改内容。E750 用两份 Lite 数据，ARM64 用 Lite 的 GeoIP 和完整的 Geosite。

| 原文件 | 文件名 | SHA-256 |
|---|---|---|
| geoip-lite.dat | geoip.dat | 0b2d80b71c59dd821f2ade2353cc1d88757692dcdd64c418619037cc526a0604 |
| geosite-lite.dat | geosite.dat | b8c5706889a8ad4a48662e84b14a4d35abf0b10de47c85c94febfad841150af5 |
| geosite.dat | geosite-full.dat | 6734dce0c57972222548ed53ecb2b7bbec0d65041a55ac57e743afe8798031a0 |

面板手动更新会从同一项目的 latest 下载两个数据文件和对应的 .sha256sum，以两份都校验通过为准。可随时恢复本目录中的版本。
