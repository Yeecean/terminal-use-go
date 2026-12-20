# SSH password 真实验收结果

- 类型：Building
- 日期：2026-12-20
- 范围：仅执行现有 `tests/ssh/p0_probe.py` 与 `tests/ssh/password_integration.py`
- 产品源码：未修改
- 分支：未切换
- 推送：未执行

## 执行结果

### 1. P0 probe

命令：

```text
python3 tests/ssh/p0_probe.py
```

结果：

- 进程返回码：`0`
- 报告 `status`：`PASS`
- Linux loopback `sshd` 启动：成功
- 强制 Askpass 解密密钥认证：成功，远端输出 `P0_ASKPASS_OK`
- host key 未知和变更拒绝：成功
- PTY、远端退出码和 ssh-agent 检查：成功
- 敏感信息扫描：`PASS`
- 临时材料清理：`true`

探针中的普通 password 记录原样为：

```json
{
  "name": "password authentication success",
  "status": "BLOCKED",
  "reason": "No disposable local OS account/password fixture is available without privilege; password success remains blocked",
  "wrong_password_path_returncode": 255,
  "wrong_password_stderr": "Connection closed by 127.0.0.1 port <动态端口>",
  "helper_rejected_password_prompt": false
}
```

### 2. password integration gate

命令：

```text
python3 tests/ssh/password_integration.py
```

结果：

- 进程返回码：`2`
- 报告 `status`：`BLOCKED`
- `probe_status`：`PASS`
- 阻断理由：`managed ordinary-password acceptance is not proven`
- 关联的 `password_record.status`：`BLOCKED`

## 明确结论

**正确 password 认证成功：未证明，不能判定成功。**

本次真实执行只证明了通用 OpenSSH Askpass、密钥认证、host key 校验、PTY、agent 和清理路径。现有探针没有可用的 disposable 本地 OS 账户/密码夹具，因此没有一次由正确 password 认证进入远端并返回 `P0_PASSWORD` 的成功结果；`password_integration.py` 也因此按设计阻断。

该结果没有使用 helper 单测替代 password 集成验收。

## 变更与提交

仅新增本工作文档，未修改产品源码。提交前按 RULE 要求保留上述真实返回码和阻断状态。
