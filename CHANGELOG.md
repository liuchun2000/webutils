# 变更日志

本项目遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 与 [语义化版本](https://semver.org/lang/zh-CN/)。

## [未发布]

### 修复

- 修复 SSH 输出分块复用 carry 底层数组导致 UTF-8 前缀被覆盖的乱码问题，并补充分块回归测试。
- HTTP 响应体读取错误不再被忽略，响应增加 `readError` 提示；多值响应头按数组返回（`Set-Cookie` 不再被逗号拼接），请求支持重复头。
- HTTP 会话关闭会取消进行中的请求；面板新增超时、跟随重定向、跳过 TLS 校验与取消按钮；WS 面板新增握手 Headers 与跳过 TLS 校验。
- UDP 拨号与 TCP 一致脱离网关 ctx deadline，`timeoutMs` 超过 120 秒时拨号阶段可用满上限。
- MQTT 3.1/3.1.1 的 publish/subscribe/unsubscribe 增加写超时与 ctx 取消，避免 broker 无响应时请求永久挂起；WebSocket 写帧与关闭帧增加写 deadline。
- SSH 信任库文件损坏或版本不受支持时显式报错，不再静默降级为 TOFU；补充网关连接断开与 `CloseAll` 的会话回收测试。
- 服务端支持 Ctrl-C / SIGTERM 优雅退出并回收活跃会话；启动参数校验端口与主机；未知 `/api/*` 路径返回 404 JSON；`HEAD` 回环跳转与 `GET` 一致。
- 统一校验与错误文案为英文，界面标签保持中文；HTTP 面板请求进行中忽略重复提交。
- 修复 README 与 RPC/驱动文档中过时的行为描述。

### 新增

- HTTP 请求集合与环境变量：面板顶部可保存/加载常用请求（方法、URL、Headers、Body、Multipart 字段与超时/重定向/TLS/流式选项），支持多套环境变量；选中环境后在 URL、Headers、Body 与 Multipart 文本字段中替换 `{{变量名}}`，未定义变量阻止发送并提示，未选环境时按字面量发送；数据明文保存在浏览器 `localStorage`（`webutils.http.collections`）。
- HTTP 流式响应查看：请求支持 `stream: true`，响应头到达即推送 `stream=start` 展示状态与 Headers，响应体按约 16KB 以 Base64 分块推送 `stream=chunk`，面板实时显示预览（上限 128 KB），结束后仍以完整 `Response` 事件写入历史与对比。
- HTTP 响应体查看增强：文本响应支持 JSON「格式化/原始」切换与响应体内搜索（大小写可选、命中计数、上一处/下一处高亮跳转，最多列出前 500 处匹配）；流式响应面板支持「保存到文件」导出当前已接收的原始字节。
- 绑定非回环地址（如 `-host 0.0.0.0`）时启动日志打印无鉴权警告；启动 URL 对通配绑定显示 `localhost`，对具体地址显示该地址。
- 升级前端开发依赖 `@types/react` 与 `typescript-eslint`，并修复传递依赖 `minimatch` 的已知漏洞。
- UDP 二进制载荷：探测报文可传 `binary: true` + `base64` 原始字节，非 UTF-8 / 含 NUL 的响应以 Base64 无损回传；面板新增「二进制」开关。
- HTTP `multipart/form-data` 请求体：支持文本字段与文件字段（文件以 Base64 上传，可指定 Content-Type），驱动生成 boundary 并覆盖 `Content-Type`；面板 Body 新增 Raw / Multipart 切换与字段编辑。
- MQTT 5.0 消息属性：发布支持 Content Type、Response Topic、Correlation Data、消息过期、Payload Format 与用户属性，订阅支持用户属性；收到的属性随消息事件回传并在面板展示，低版本携带属性返回明确错误。
- MQTT 二进制载荷：3.1/3.1.1 与 5.0 的发布均支持 `binary: true` + `base64`，收到的非 UTF-8 / 含 NUL 消息以 Base64 展示。
- 超时工具统一到 `driverutil.ResolveTimeout` / `DetachedTimeout`（HTTP / TCP / UDP 与 WS 心跳上限共用同一套校验），减少各驱动重复逻辑。
- HTTP 响应支持二进制 / 非 UTF-8 内容：后端以 `binary: true` + `bodyBase64` 无损回传，并返回 `sizeBytes`；响应面板默认以 Hex 预览（文本可切换），支持按原始字节导出 Body 文件（文件名优先取 `Content-Disposition`，其次取 URL 末段）。
- HTTP 响应历史与对比：同一会话内保留最近 50 次响应（时间、方法、URL，按条数与约 16M 字符总量裁剪），响应面板可选择历史响应查看，并与基准响应对比状态、耗时、大小、最终 URL、Headers 差异与 Body 行级差异；旧会话迟到的响应事件不再覆盖当前状态。
- 补充驱动边界测试：WebSocket 对端不读时的写阻塞超时与 Close 释放、HTTP 响应体流式读取中途取消、MQTT 断线重连后 broker 不 ACK 时的 publish 超时。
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
