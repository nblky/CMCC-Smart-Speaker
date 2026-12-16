# 原厂固件分析样本

每个型号的 `SHA256SUMS` 固定一组原厂**分区**的原始字节。`images/` 是本地副本，不参与编译、打包或 Git 提交。不是整机备份或可刷写升级包。分发前仍需确认原厂授权并审查分区内的设备标识、证书和配置。

| 目录 | 样本 | 不收录 |
| --- | --- | --- |
| `cmcc-s1` | 2019-05 版，2026-12-13 读取的逻辑引导、TPL、logo、Recovery、boot、system 和所选 DTB | misc、保留区、data、OOB |
| `cmcc-sl1` | 20190420022455，2026-12-02 NAND 备份解扰后的 UBOOT、BOOTIMG1、ROOTFS1 完整分区，按原机 GPT 哈希核对 | 原始 NAND、NVRAM、USRDATA、修改版 ROOTFS |
| `cmcc-mini-s1i` | `miniS1-box-v2`，2026-12-05 至 06 的 U-Boot、kernel、recovery、system 逻辑镜像 | NV、userdata、带 OOB 的 nanddump |

在仓库根目录用 Python 3.11+ 导入已有的同版分区目录。只复制清单列出的文件，整组校验通过后才出现 `images/`，不会覆盖已有目录。不同修订的样本请另建清单，不要放宽哈希检查。

```sh
python3 tools/import-factory-firmware.py cmcc-s1 /path/to/s1-partitions
python3 tools/import-factory-firmware.py cmcc-sl1 /path/to/sl1-partitions
python3 tools/import-factory-firmware.py cmcc-mini-s1i /path/to/mini-partitions
(cd factory-firmware/cmcc-s1/images && shasum -a 256 -c ../SHA256SUMS)
```
