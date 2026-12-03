# P1 pattern 等待的 UTF-16 码元兼容

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 4 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3，Node 24.16.0。

针对上一记录发现的非 `u` 模式 emoji 差异，在 `regexp2` 匹配前将屏幕文本和模式中的补充平面字符转换为独立 UTF-16 代理码元的内部表示，同时处理模式中显式的 `\uD800`–`\uDFFF`；启用 `(?u)` 时仍按 Unicode 字符匹配。匹配超时限制保持不变，转换仅用于匹配，不改变用户可读画面。

以 Node 实际核对并加入 Go 测试：`^.$` 在默认多行、非 `u` 模式不匹配单个 emoji，`^..$` 匹配；`(?u)^.$` 匹配；字面 emoji、显式代理对、量词和字符类的这些样本也符合预期。无 CGO 相关测试四轮、`go vet ./...` 和 race 相关测试通过。

此前一次延迟 pattern 测试超时但最终画面已有目标行；测试当时在 PowerShell 提示符就绪前发送命令。本轮改为先等待明确提示符，后续连续复跑通过，但不能确定这就是此前偶发超时的唯一原因。

此修复关闭已记录的 emoji 码元样本差异，并不证明 `regexp2` 与 JavaScript 的全部 RegExp 语法和行结束符语义一致；仍需后续兼容对照。前述 `p1-pattern-wait.md` 中的该特定 emoji 差异已由本记录更新。
