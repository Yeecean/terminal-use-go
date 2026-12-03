# P0 复审整改：SSH 交互往返

- 类型：Building；依据：`workdocs/plans/p0-windows-review-fixes.md` 第 5 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3；Windows OpenSSH 客户端和本机 WSL Rocky Linux 9.8 的临时 OpenSSH 服务端。

探针使用 Windows PowerShell 和系统 `ssh.exe -tt` 进入交互式 POSIX Shell，严格检查主机密钥。等待本次远端提示符并设置可辨识提示符后，单独输入算术生成的 `p0-ssh-42`，按整行确认输出，再单独发送 `exit`，等待新的外层提示符并确认本地输出 `after-ssh-4`。分别检查就绪、远端输出和退出恢复。允许通过 `P0_SSH_PORT` 和 `P0_SSH_KNOWN_HOSTS` 指定测试端口及主机密钥文件；不提供它们时沿用 OpenSSH 默认设置。连接目标及文件路径不写入探针检查结果。

实测使用仅监听回环地址的临时 WSL sshd、临时客户端密钥和独立的已固定主机密钥文件，未修改现有 SSH 配置或用户的 authorized_keys。正例显示远端提示符、远端输出、退出及本地输出全部通过，探针退出 0。临时 overlay 省略远端输入时报告 `remote output missing`、省略退出时报告 `Windows prompt after SSH exit missing`，均退出 1。使用空的主机密钥文件时无法连接、探针退出 1，且该文件保持为空。

此次仅覆盖本机回环 SSH 测试环境，未验证其他远程主机或两级 SSH 嵌套（T07）。终端 VT 回写链路和进程句柄偶发增长仍是独立的未关闭问题。
