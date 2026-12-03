# P1 硬重置覆盖值边界

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 5 节。

复核时发现，硬重置明确传入 `rows=0` 会因底层配置的零值默认行为被当成省略，而不是按上游 1–1000 范围拒绝。现对显式 `cols`、`rows` 覆盖值先做边界校验，同时拒绝明确给出的空 Shell 或工作目录；失败发生在启动新进程之前，原实例仍保留。

Windows 实机的 Command Session 重置测试增加 `rows=0` 负例，并继续检查无效 cwd 不替换旧实例、有效硬重置重跑命令。无 CGO 三轮及 race 一轮均通过。
