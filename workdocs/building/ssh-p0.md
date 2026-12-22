# SSH P0 Linux 本地技术探针记录

- 类型：Building
- 日期：2026-12-20
- 工作范围：只新增 `tests/ssh/p0_probe.py`，更新本文件；未修改产品源码、`tools.json`、README 或规划文件。
- 依据：[SSH 扩展规划](../plans/ssh-module.md) 第 5、8、9.4 节与 [工作规则](../../RULE.md)。
- 平台：Linux amd64，当前 UID `1000`，默认 Shell `/bin/bash`。
- 状态：**Linux 本地 P0 探针通过；普通密码成功认证和 Windows 运行验证保持 BLOCKED。**

## 1. 环境与工具核对

实际执行：

```sh
command -v ssh ssh-keygen ssh-agent ssh-add sshd ssh-askpass
ssh -V
/usr/sbin/sshd -V
ssh-keygen -V 2>&1 | head -2
ssh-agent -V 2>&1 | head -2
```

结果：

- 找到 `/usr/bin/ssh`、`/usr/bin/ssh-keygen`、`/usr/bin/ssh-agent`、`/usr/bin/ssh-add`、`/usr/sbin/sshd`。
- `ssh -V`：`OpenSSH_10.2p1 Ubuntu-2ubuntu3.8, OpenSSL 3.5.5 27 Jan 2026`。
- `sshd -V`：同上，版本信息写入 stderr，命令返回版本字符串。
- `ssh-keygen -V` 与 `ssh-agent -V` 均提示该选项需要参数/不支持，输出各自 usage；不能用这两个命令单独取得版本，版本由同一 OpenSSH 发行版的 `ssh -V`/`sshd -V` 记录。
- `ssh-askpass` 未找到（`command -v` 没有对应输出）。本探针使用仓库测试目录生成的受控 helper 验证 OpenSSH 的 Askpass 调用语义，不把系统图形 Askpass 当作已安装依赖。

## 2. 可重复探针

文件：[tests/ssh/p0_probe.py](../../tests/ssh/p0_probe.py)

探针每次在带空格的临时目录中创建并最终清理：

- ed25519 临时 host key、未加密用户 key、加密用户 key；
- 带空格的 `sshd_config`、`authorized_keys`、严格 `known_hosts`、空 known_hosts 和错误 known_hosts；
- 带空格的 Askpass helper、helper 日志、Agent Unix socket；
- 只含合成 passphrase 的权限为 `0600` 的测试材料文件。

sshd 只监听 `127.0.0.1` 的临时高位端口，使用独立配置，未连接真实外部主机，也未读写用户已有 SSH 配置、known_hosts、authorized_keys 或已有 Agent。ssh 客户端统一使用固定可执行文件、`-F /dev/null`、`StrictHostKeyChecking=yes`、`GlobalKnownHostsFile=/dev/null`、`IdentityAgent=none`（Agent 用例除外）和带内部引号的 `UserKnownHostsFile`。探针输出 argv 时遮蔽合成 passphrase，只记录相关环境变量名，不记录环境值。

受控 helper 从私有测试文件读取合成 passphrase，只接受包含 passphrase 的提示；它记录 PID、参数数量、提示类别和长度，不记录提示文本或返回值。helper 在强制 Askpass 测试中暂停，探针同时检查 ssh/helper 进程的 `/proc/*/cmdline` 与 `environ`。

## 3. 实际执行命令与结果

### 3.1 语法与完整探针

```sh
python3 -m py_compile tests/ssh/p0_probe.py
python3 tests/ssh/p0_probe.py
```

最终结果：两个命令均返回 `0`；探针 JSON 顶层为：

```json
{
  "platform": "Linux",
  "status": "PASS",
  "failed": [],
  "system_askpass": null,
  "temporary_material_removed": true
}
```

探针内部实际命令均在 JSON 的 `records[].argv` 中记录，结果如下：

| 探针项目 | 实际结果 |
| --- | --- |
| `ssh-keygen` 生成 host/user/加密 user key | 3 次均返回 0；加密 passphrase 已遮蔽 |
| `sshd -t -f <含空格配置>` | 返回 0 |
| 隔离 `sshd -D -e` | 监听 `127.0.0.1` 成功 |
| `SSH_ASKPASS_REQUIRE=force`、无 `DISPLAY`、加密 key | helper 实际调用；SSH 返回 0，输出 `P0_ASKPASS_OK` |
| 去掉 `SSH_ASKPASS_REQUIRE=force` 且无 `DISPLAY` | helper 未调用；SSH 返回 255，认证失败 |
| 空 known_hosts、StrictHostKeyChecking=yes | 返回 255，`No ED25519 host key is known`；helper 未调用 |
| 错误 host key | 返回 255，`REMOTE HOST IDENTIFICATION HAS CHANGED`；helper 未调用 |
| 非 PTY 远端命令 | 输出 `P0_EXIT`，SSH 返回远端退出码 7 |
| PTY、窗口 24x80 | 远端 `tty` 为 `/dev/pts/*`，`stty size` 为 `24 80`，SSH 返回 7 |
| `ssh-agent -a <含空格 socket>` | 返回 0；socket 路径含空格 |
| `ssh-add <加密 key>` | 返回 0，使用强制 Askpass |
| Agent 认证 | 输出 `P0_AGENT_OK`，SSH 返回 0；Agent 进程清理为 true |
| helper 收到 `user@127.0.0.1's password:` | 返回 19，stdout 为空，未交付 passphrase |
| 取消 Askpass 等待中的 SSH | SSH 被 SIGTERM 结束（返回 -15）；helper 清理为 true |
| 敏感信息扫描 | PASS；`/proc` argv/env、helper 日志、SSH 输出和 sshd stderr 均未发现合成 passphrase |
| 临时测试材料清理 | PASS；临时目录已删除 |

### 3.2 本轮前的探针修正记录

以下失败是探针实现错误或夹具错误，已修正并在最终运行中复验，不能作为产品失败：

1. 第一次执行返回 1：`UserKnownHostsFile` 的 `-o` 值未在内部引用含空格路径，所有连接误报 host key 未知；同时 key 生成命令的 `-N` 值进入了记录。已修正路径引用和全字段脱敏。
2. 第二次执行返回 1：SSH 目标放在选项之前，后续 `-i/-o` 被当成远端命令参数。已将目标放在全部选项之后。
3. 第三次执行返回 1：加密用户 key 的公钥没有加入隔离 `authorized_keys`，导致 Askpass/Agent 之后仍认证失败。已加入对应公钥。
4. 后续执行返回 0；最终又复跑一次，确认 helper 日志实际被扫描，并确认临时材料删除。

## 4. 阻塞与未覆盖

### BLOCKED

- **普通密码正确认证成功：BLOCKED。** 当前非特权用户没有可控的一次性本地 OS 账号和密码数据库夹具。隔离 sshd 已启用 `PasswordAuthentication yes`，但本次不能安全地设置或读取当前账户密码，也不能把真实账户密码用于测试。密码成功路径没有标记通过；探针只记录了该项 BLOCKED。
- **Windows amd64 runtime：BLOCKED。** 当前环境没有 Windows 真机，未验证 `ssh.exe`、Windows Askpass 强制语义、Named Pipe、ACL、ConPTY 或 Windows 路径清理。Linux 结果不能替代 Windows 证据。
- **系统图形 Askpass：BLOCKED/未安装。** `ssh-askpass` 不在 PATH；本次验证的是自带受控 helper 与 OpenSSH 的调用边界，不是桌面 Askpass 包的可用性。

### 已覆盖但不能外推的边界

- 已覆盖 Linux OpenSSH 的固定 `ssh`、`ssh-keygen`、`ssh-agent`、`ssh-add`、loopback `sshd`、PTY、Agent、Askpass force、无 DISPLAY、严格 host key、路径空格、远端退出码、取消和敏感信息扫描。
- 未连接真实外部主机，未验证网络不可靠、跳板、ProxyCommand、MFA、keyboard-interactive、口令变更、跨发行版差异或真实远程主机。
- helper 是 P0 的受控技术探针，不是产品级 broker/IPC 实现；尚未证明一次性连接 capability、目标绑定、过期/重复请求、并发隔离等 P1 约束。
- 未运行 Windows 交叉构建、Go 全量测试、race 或 vet；这些属于产品/平台回归，不能由本次 SSH 技术探针代替。

## 5. 结论

Linux 本地技术门禁中，OpenSSH 的强制 Askpass 在无图形环境下可被实际触发；PTY、含空格路径、严格 host key 拒绝、Agent 认证、退出状态和敏感信息边界均有受控 loopback 证据。未知或变更 host key 在 Askpass helper 之前被拒绝，密码不会进入 argv、环境、PTY、SSH/helper 日志或 sshd stderr。

Linux 的自动 password 成功仍为 **BLOCKED**，因此本记录不能授权进入自动 password P1，也不能推导 Windows 支持。下一步需要在明确授权的 Linux 临时账号/密码服务和 Windows 真机上分别补证据。
