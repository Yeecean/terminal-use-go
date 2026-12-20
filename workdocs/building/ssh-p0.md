# SSH P0 Linux 本地技术探针记录

- 类型：Building
- 日期：2026-12-20
- 起点与提交：分支 `feat/linux-support`，起点 `e6f0bd0`，提交前 HEAD `b469d08`（另有并发规划文档提交，本文件未涉及）
- 依据：[SSH 扩展规划](../plans/ssh-module.md) 第 5、8 节与 [工作规则](../../RULE.md)
- 状态：**未完成**。执行期间按用户指令立即停止探针并提交已有结果，未编写 `tests/ssh/` 下的可复现探针，也未修改产品源码或规划书。

## 环境与工具

- 主机：Ubuntu Linux，内核 `7.0.0-48-generic x86_64`，当前 UID/GID 为 `1000`，默认 Shell 为 `/bin/bash`。
- OpenSSH：`OpenSSH_10.2p1 Ubuntu-2ubuntu3.8`，`OpenSSL 3.5.5 27 Jan 2026`。
- 已找到工具：`/usr/bin/ssh`、`/usr/sbin/sshd`、`/usr/bin/ssh-keygen`、`/usr/bin/ssh-agent`、`/usr/bin/ssh-add`。
- Askpass：`ssh-askpass` 不在 `PATH` 中，且未发现 `/usr/lib/openssh/ssh-askpass`、`/usr/libexec/openssh/ssh-askpass`、`/usr/bin/ssh-askpass`。本机没有可复用的系统 Askpass。
- 其他工具：Go `1.27.3`、Python `3.14.4`、GCC `15.2.0`。Python 有 `cryptography`，没有 `paramiko` 或 `asyncssh`。
- 当前桌面会话存在 `DISPLAY=:0` 和 `WAYLAND_DISPLAY=wayland-0`；本次没有执行清除图形环境变量后的 Askpass 测试。

## 已执行的实际验证

### 工具与版本

```sh
ssh -V
/usr/sbin/sshd -V
for tool in ssh sshd ssh-keygen ssh-agent ssh-add ssh-askpass; do command -v "$tool"; done
```

结果确认客户端和服务端均为 OpenSSH 10.2p1，`ssh-keygen`、`ssh-agent`、`ssh-add` 存在，系统 Askpass 缺失。`sshd -V` 与 `ssh -V` 均返回版本字符串。

### 非特权 `sshd` 可启动性

以当前 UID `1000` 使用临时 ed25519 主机密钥和独立 `sshd_config` 启动 `/usr/sbin/sshd -D -e -f <config>`：

- `Port 0` 被 `sshd` 拒绝，报 `Badly formatted port number`。
- 改用回环高位端口后，`/usr/sbin/sshd -t` 返回 `0`；进程输出 `Server listening on 127.0.0.1 port 22222`，随后由探针以 `SIGTERM` 结束。
- 这表明当前非特权账户可以在隔离配置下启动回环 `sshd`，不需要修改系统 `/etc/ssh` 或使用真实外部主机。

### 真实 `sshd` 回环公钥、PTY 与退出码探针

使用 Python 临时目录（目录路径含空格）生成独立的 ed25519 主机密钥和用户密钥，启动当前 UID 可终止的隔离 `sshd`。隔离配置仅监听 `127.0.0.1` 高位端口，启用公钥认证，禁用密码、键盘交互、PAM、Agent 转发、TCP 转发和 X11；为适配临时目录使用 `StrictModes no`，未修改用户已有 SSH 配置或 `authorized_keys`。

客户端使用独立的 `/dev/null` 配置，执行严格主机密钥校验：

```text
-F /dev/null
-o StrictHostKeyChecking=yes
-o UserKnownHostsFile="<含空格的 known_hosts 路径>"
-o GlobalKnownHostsFile=/dev/null
-o IdentitiesOnly=yes
-o IdentityAgent=none
-o BatchMode=yes
-i "<含空格的测试私钥路径>"
-p <测试端口>
```

实测结果：

- 非 PTY 远程命令输出 `P0_OK`，SSH 退出码为 `7`，证明完整公钥认证、命令执行及退出状态传播成立。
- 使用 `ssh -tt` 可分配 PTY，并进入远端交互 Bash，观察到测试提示符 `P0> `；远端 `tty` 输出 `/dev/pts/1`。
- 该次一次性 Python 探针未在 `pty.fork()` 后设置初始窗口大小，远端 `stty size` 返回 `0 0`。PTY 断开时探针在读取 EOF 时退出循环，尚未显式 `waitpid` 断言 PTY 会话的最终退出码，因此不能把“PTY 下退出码 7 已验证”记为通过。
- `known_hosts`、主机密钥、用户密钥和临时目录均使用了含空格路径；未单独验证 `UserKnownHostsFile` 未加引号时的失败行为，也未验证 Askpass 路径或 IPC socket 路径含空格的场景。

## 未覆盖与阻塞项

由于用户在探针实施过程中要求停止并提交既有结果，以下 P0 门禁均未执行，不能视为通过：

- `SSH_ASKPASS_REQUIRE=force` 在 PTY 与无图形环境下的实际行为，以及不带 `force` 时的对照行为。
- 受控本地密码服务端、密码自动认证、错误密码拒绝和 Askpass 私有 IPC。
- Askpass 对非预期提示（口令、passphrase、MFA 等）的拒绝，以及一次性请求和连接绑定。
- 未知主机密钥、变更主机密钥和空 `known_hosts` 的拒绝诊断。
- PTY resize、PTY 下的最终退出状态以及真实密码认证失败/超时的错误分类。
- 合成密码是否出现在 SSH/Askpass 子进程 `argv`、环境、PTY 屏幕、日志或普通临时文件中。
- `ssh-agent`/`ssh-add` 实际加载密钥及 Agent 认证；目前仅确认可执行文件存在。`ssh-keygen` 仅用于生成临时测试密钥。
- 基于 `LocalCommand` 或等价机制的可信认证完成/就绪状态信号。
- Windows 真机上的 `ssh.exe`、Askpass、Named Pipe 和 ConPTY 验证；本次环境只有 Linux。
- `tests/ssh/` 下的自动化探针与回归脚本尚未创建，上述一次性验证没有保存为可重复执行脚本。

## 结论

已完成 Linux 宿主 OpenSSH 工具清单，并验证当前非特权 UID 可以运行隔离回环 `sshd`，完成严格主机密钥校验下的公钥认证、远端命令执行、退出码传播和基本 PTY 分配。系统 Askpass 缺失。

本次 P0 未完成，不能据此进入正式自动认证实现，也没有任何 SSH 自动密码登录成功结论。后续应从 `tests/ssh/` 的受控可复现探针继续，补全 Askpass/IPC、严格主机密钥拒绝、敏感信息泄漏扫描、窄范围就绪信号及 Windows 真机验证。
