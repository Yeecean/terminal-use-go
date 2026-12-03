# P0 复审整改：Resize 前后断言

- 类型：Building；依据：`workdocs/plans/p0-windows-review-fixes.md` 第 2 节。
- 环境：Windows 11 build 26200 amd64、Go 1.27.3、ConPTY。

在同一 PowerShell 子进程内，先用单独标记读取 80×24，核对 VT 也是 80×24；调用 Resize 后再次读取以不同标记生成的整行尺寸，核对 VT 变为 100×20。标记数值来自子进程控制台属性，命令回显不能满足整行断言。

| 实验 | 实际结果 |
| --- | --- |
| 正例 | 子进程前后尺寸均匹配，VT 从 80×24 变为 100×20；探针退出 0。 |
| 临时 overlay 跳过 ConPTY Resize | `resize-child-report` 失败，子进程后值未匹配；退出 1。 |
| 临时 overlay 跳过 VT Resize | `resize-child-report` 失败，VT 仍为 80×24，子进程后值也未匹配；退出 1。 |

负例均使用原断言路径及独立临时构建。由于其他检查尚未整改，探针整体退出 0 不代表 P0 已通过。
