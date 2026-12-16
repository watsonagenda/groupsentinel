# 消息引擎基线来源与后续修改记录

## 来源

- 发布归档：`https://github.com/XingYunStar/NapCatQQ`
- 上游 tag：`v4.18.42`
- 上游 commit：`9335843246e3b7a17944861f3ac8731a259732c2`
- 导入日期：2026-12-17
- 下载方式：`gh api repos/XingYunStar/NapCatQQ/tarball/9335843246e3b7a17944861f3ac8731a259732c2`
- 归档 SHA-256：`2fba95fb65e08b449c09c238b8a7da3a652f88b813e9a8ba8f299cf4b1c98b3b`

## 导入说明

- 导入路径：`protocol/src/`，保持上游目录结构，不做择优拼接或重排。
- 上游 `LICENSE` 已保留在 `protocol/src/LICENSE`，许可证原文见本文档末尾。
- 导入 commit 不改动仓库内任何 Go / Swift 代码。
- 首次导入误取了 `MingTianSang/NapCatQQ` 的 `ba0a53dd372dbc4c4bfc83cf7132997459605210`；经与 v4.18.42 发布产物核对，该提交比发布 tag 落后 9 个源码提交，无法复现基线，已整体对齐到精确的发布 commit。

## 排除清单

导入时排除以下路径，均不属于消息引擎源码：

- `.git/`
- `.github/`
- `node_modules/`
- `dist/`
- `out/`
- `build/`
- `cache/`

本次上游 tarball 实际包含且被排除的只有 `.github/`；快照内不存在其他已提交的构建产物或缓存目录。

## 后续修改记录

| 日期 | 修改内容 | 对应 commit |
| --- | --- | --- |
| 2026-12-17 | 精确对齐 v4.18.42 发布 tag 源码；无项目侧源码改动 | 本 commit |

## 许可证原文

Limited Redistribution License for NapCat

Copyright © 2024 Mlikiowa

1. Usage and Reproduction:
   - Unauthorized use, reproduction, modification, or distribution of this code is prohibited without explicit permission from the main author of the NapCat repository.

2. Redistribution:
   - Redistribution of this code is permitted, provided that the full text of this license is included, and the source and copyright information is clearly stated.
   - Minor modifications and extensions are allowed for redistribution purposes, but the modified code must not be publicly released.

3. Non-Commercial Use:
   - This code is not to be used for any commercial purposes.

4. Additional Permissions:
   - Any rights not explicitly addressed in this license must be requested from and granted by the main author of the NapCat repository.

5. Disclaimer:
   - This code is provided "as is," without any express or implied warranties, including but not limited to the implied warranties of merchantability and fitness for a particular purpose. In no event shall the author be liable for any damages or other liability arising from, out of, or in connection with the use or distribution of this code.
