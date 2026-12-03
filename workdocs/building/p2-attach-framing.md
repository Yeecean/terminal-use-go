# P2 Windows Attach 帧协议

- 类型：Building；依据：`workdocs/plans/p2-p4-windows-v1-delivery.md` 第 4 节。

`internal/attach` 实现上游的 1 字节类型加 4 字节大端长度格式：DATA `0x01`、RESIZE `0x02`、DETACH `0xff`。先验证类型及长度再分配并读取载荷；Resize 要求十进制 `cols,rows` 且每维 1–1000，Detach 载荷为空。单帧 DATA 额外限制 1 MiB，后续管道发送大快照时必须分帧；该限制用于防止未认证的本机管道连接要求无界分配。

测试使用单字节分片读取、短写入以及中文数据验证帧重组，并验证超长帧头、未知类型、截断、非法 Resize 和非法 Detach。普通测试、`go vet ./...` 和 race 通过。临时 overlay 放宽帧大小上限时，相同超限帧头断言在读取载荷前未拒绝、测试失败退出 1。

本提交只实现帧的编码、解码和边界检查；Named Pipe、ACL、订阅、快照回放、交互 CLI 和慢客户端处理还未接入，不会对外宣称 Attach 可用。
