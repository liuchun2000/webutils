# 变更日志

本项目遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 与 [语义化版本](https://semver.org/lang/zh-CN/)。

## [未发布]

### 新增

- 英文 README（`README.en.md`）、界面截图、WS RPC 客户端示例（`examples/ws-rpc.mjs`、`docs/rpc-examples.md`）以及 FAQ 与路线图。
- 社区治理文件：`CODE_OF_CONDUCT.md`、Issue 表单（缺陷报告 / 功能建议）与 PR 模板；`SECURITY.md` 漏洞报告改为私有披露流程。
- 安装脚本 `install.sh`（macOS / Linux）与 `install.bat`（Windows）：自动识别平台与架构、下载最新正式版或指定版本、校验 SHA-256、安装到用户目录并处理 PATH。

## [0.1.0] - 2026-12-25

首个正式发布版本，提供内嵌前端的单文件二进制与六平台发布包。

### 新增

- 单二进制本地 Web 服务与插件式会话/驱动架构，支持 HTTP、TCP、UDP、WebSocket、SSH、MQTT 3.1/3.1.1/5.0。
- HTTP/WS/TCP/SSH/MQTT 可选 SOCKS5、HTTP CONNECT 代理；HTTP 调试台支持粘贴 curl、fetch / Node.js fetch 与 PowerShell 命令自动填充。
- SSH 密码、PEM/OpenSSH 私钥（可带口令）与本机 ssh-agent 三种认证方式；后端 `~/.webutils/ssh_known_hosts.json` 主机指纹信任库。
- WebSocket 二进制帧发送与帧记录；MQTT 自动重连订阅恢复、心跳与 5.0 会话过期参数。
- SSH 命令历史与连接历史、长连接状态条、凭据一键清除。
- 跨平台 CI 六平台矩阵（linux/darwin/windows × amd64/arm64）、E2E 冒烟、`govulncheck`、前端 ESLint 与 Dependabot 每周检查；Go 1.27.5 与前端工具链升级。

### 修复

- SSH 主机指纹改为标准 TOFU：首次自动信任、变更阻断并需显式确认、手填指纹严格校验。
- MQTT 5.0 自动重连后重新下发订阅快照，避免订阅丢失。
- 打通 HTTP `timeoutMs` 最大 1 小时上限并同步前端 RPC 超时；响应 4MB 截断提示与自定义 `Host` 头生效。
- WS 心跳精确匹配期望响应，避免误吞业务 `ping`/`pong`；UDP 拨号与 DNS 解析同受 `timeoutMs` 约束。
- Windows 检出行尾统一为 LF，UDP 关闭端口测试按平台期望适配。

### 安全

- 移除未接入的 `vault` 骨架，明确浏览器 `localStorage` 为便利存储而非保险库；私钥与口令仅驻留内存。
- SSH 主机指纹信任库迁至后端（目录 0700、文件 0600 原子写），浏览器与 RPC 客户端共享。

[0.1.0]: https://github.com/liuchun2000/webutils/releases/tag/v0.1.0
