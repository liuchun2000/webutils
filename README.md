# webutils

**中文** | [English](README.en.md)

本地网络工具集：单二进制本地 Web 服务，浏览器访问即用，隐私数据不出本机。

## 特性

- 无登录，启动后浏览器打开 `http://localhost:8421/` 即可使用；通过 `127.0.0.1` 访问页面时会自动跳转到 `localhost`，避免浏览器按不同源隔离 SSH 连接历史等本地数据
- 所有协议连接由本地服务发起，密码 / token 等敏感数据不出用户网络
- 统一会话抽象 + 插件式协议驱动，后端新增协议只需实现 `session.Driver` 并注册；带交互界面的协议还需前端适配（见 [驱动开发指南](docs/driver-authoring.md)）
- HTTP 调试台支持粘贴 curl、fetch / Node.js fetch 与 PowerShell 请求命令自动填充
- 支持 TCP/UDP 端口探测、WebSocket (ws/wss) 双向交互、SSH 终端（密码 / 私钥 / ssh-agent）与 MQTT 3.1/3.1.1/5.0 客户端；HTTP/WS/SSH/TCP/MQTT 均可配置 SOCKS5 或 HTTP CONNECT 代理，UDP 不支持代理
- 长连接面板（SSH / WebSocket / MQTT）在输出区或消息区顶部常驻连接状态条，被动断开时标注原因与时间，不会只剩一个悄悄复位的按钮

HTTP 调试台的 Header 和 Body 编辑区会随窗口高度伸展。响应显示在右侧，事件日志位于请求编辑区下方。粘贴受支持的请求命令时，会自动提取 URL、请求方法、Header 和 Body；普通文本仍按原样粘贴。面板可设置请求超时、勾选「跟随重定向」「跳过 TLS 校验」与「流式查看」，请求进行中可点「取消」中止；勾选流式查看后，响应头到达即先显示状态与 Headers，响应体随下载逐步显示预览（按 UTF-8 解码，预览上限 128 KB，最终以完整响应为准），流式过程中可点「保存到文件」导出已接收到的原始字节（服务端最多下发 4 MB，不受预览上限影响），完整响应到达后再替换为常规响应面板并写入历史。同名请求头可按行重复填写并原样发送多个取值，响应头按多值逐条展示（`Set-Cookie` 不会被逗号拼接），响应体读取不完整时会在 Body 区标注读取错误。文本响应体支持 JSON 在「格式化」与「原始」之间切换，并可在当前响应体内搜索（大小写可选、显示命中计数、上一处/下一处跳转并高亮，最多列出前 500 处匹配）。Body 可在 Raw 与 Multipart 之间切换：Multipart 模式按字段添加文本或文件（文件选完后以 Base64 提交，可指定 Content-Type，缺省 `application/octet-stream`），请求的 `Content-Type` 由驱动生成 `multipart/form-data; boundary=...` 并覆盖手填值。顶部的请求集合可保存/加载常用请求（方法、URL、Headers、Body、Multipart 字段与请求选项），并可维护多套环境变量；选择环境后，URL、Headers、Body 与 Multipart 文本字段中的 `{{变量名}}` 会在发送前替换（未定义的变量会阻止发送并提示；未选择环境时按字面量发送，不做替换）。同一 HTTP 会话内保留最近 50 次响应历史（时间、方法、URL，按条数与总内容大小约 16M 字符裁剪，始终保留最新一条），可在响应面板下拉选择历史响应查看，点击「对比」与基准响应比较状态、耗时、大小、最终 URL、Headers 差异与 Body 行级差异（二进制响应只比较字节，过大文本提示导出后对比）；切换驱动、取消、清空、重连或会话配置变更会清空历史。

顶部驱动选择器可切换协议界面。TCP 探测进行 TCP 建连；UDP 探测会发送用户指定报文（可勾选「二进制」并按 Base64 输入原始字节）并等待响应，非 UTF-8 或含 NUL 的响应以 Base64 无损展示，UDP 无响应只表示结果不确定，不能据此断言端口关闭。WebSocket 提供消息和 Shell 两种交互风格，消息模式支持切换二进制发送（输入 Base64），右侧面板记录最近 1000 条应用层收发帧（方向、时间、大小、文本或二进制 Base64 内容），包括心跳和控制消息；Shell 终端仅屏蔽 `resize` 等终端控制帧，业务文本（含 `ping`/`pong`）照常输出。Shell 使用 xterm.js 转发原始按键并渲染服务端回显，默认开启本地回显（服务端也回显时可关闭），连接就绪时发送一次终端初始尺寸帧，之后忽略窗口尺寸变化。心跳周期设置为 0 可关闭；响应文本缺省与心跳消息相同（原样回显），仅与已发心跳匹配的响应才被屏蔽，消息模式可配置是否显示心跳及响应，Shell 模式强制屏蔽。WS 面板可填写握手 Headers（每行 `key: value`），并提供「跳过 TLS 校验」选项。MQTT 发布支持二进制载荷（Base64 输入，3.1/3.1.1 与 5.0 均可）与 MQTT 5.0 消息属性（Content Type、Response Topic、Correlation Data、消息过期秒数与每行 `key: value` 的用户属性）；收到的二进制消息以 Base64 标注展示，5.0 消息属性列在消息下方，3.1/3.1.1 携带属性会返回明确错误。

SSH 使用 xterm.js 终端模拟器渲染 ANSI 输出并转发原始按键，默认端口为 22，支持 PTY 尺寸同步；支持密码、私钥（PEM / OpenSSH 格式，可带口令）与本机 ssh-agent 三种认证方式，私钥与口令只保留在当前页面内存，不写入浏览器存储与连接历史，刷新或重新打开页面后需重新选择；ssh-agent 在 macOS/Linux/Unix 通过 `SSH_AUTH_SOCK` 指向的 Unix socket 连接，Windows 通过 OpenSSH Authentication Agent 的命名管道 `\\.\pipe\openssh-ssh-agent`（也兼容 `SSH_AUTH_SOCK` 指定的管道或 AF_UNIX socket），使用前需先执行 `ssh-add` 添加密钥。主机指纹信任库保存在本地服务的 `~/.webutils/ssh_known_hosts.json`（0600 原子写，浏览器与 RPC 客户端共享），首次连接自动记住指纹（TOFU）并在界面提示，后续指纹变更时阻断并要求显式确认，也可手动填写指纹启用严格校验；信任库文件损坏或版本不受支持时连接直接报错，不会静默降级为重新 TOFU；代理为可选项，支持用户名/密码。

MQTT 客户端支持 `mqtt://` 和 `mqtts://`，可选择 3.1、3.1.1 或 5.0，提供订阅、取消订阅、独立的订阅/发布 QoS、Retain、遗嘱消息和收发消息查看。面板提供「自动重连」勾选框，3.1/3.1.1 与 5.0 各记一份选择：3.1/3.1.1 默认关闭（断线即结束会话，按钮复位为「连接」），5.0 默认开启（autopaho 本身就会持续重连）。开启后断线不会结束会话——断连原因以系统消息写入消息面板，状态条转为琥珀色「连接已中断（时间），正在自动重连…」，恢复后自动变回「已连接」、追加一条 `连接已恢复` 并由驱动重新下发已订阅主题；关闭时被动断连会保留已有消息、追加一条 `连接已断开：原因` 系统消息，并在状态条标注结束时间与原因。

### 代理支持

HTTP、WebSocket、SSH、TCP、MQTT 的面板均提供可选代理配置（`mqtts`/`wss` 等 TLS 目标在隧道内照样完成 TLS 握手）。代理类型及语义：

| 类型 | 说明 |
| --- | --- |
| `socks5h` | SOCKS5，目标域名交给代理解析（默认推荐，DNS 走代理出口，适配智能 DNS / ECS） |
| `socks5` | SOCKS5，本地解析域名后把 IP 交给代理 |
| `http` | HTTP CONNECT 隧道，CONNECT 请求带目标域名，由代理解析 |
| `https` | 先与代理建立 TLS，再发 HTTP CONNECT |

- HTTP 调试台用 `http.Transport` 走代理；WS/TCP/SSH/MQTT 用统一拨号层建立 CONNECT/SOCKS5 隧道。
- 未配置代理时保留 Go 默认的 `http_proxy`/`all_proxy` 等环境变量回退行为。
- **UDP 不支持代理**：HTTP CONNECT 无法承载 UDP，SOCKS5 UDP 需单独的 UDP ASSOCIATE 协议，故 UDP 探测固定直连。
- 每个面板的代理都有「启用代理」勾选框：勾选后才显示并应用代理参数，取消勾选则即使参数仍保留也不走代理（回到直连 / 环境变量回退）。代理配置随会话保存；修改代理或取消勾选后下一次请求会自动重建 HTTP 会话，切换驱动或断开连接会关闭旧会话并清理内存中的会话状态。

各协议面板会在当前浏览器本地记住上次使用的参数，切换协议或刷新页面后自动回填。SSH 密码按 `host:port:username` 单独记忆（连接成功时保存，切换目标或从历史连接选择时自动回填），MQTT 密码、各协议面板的代理账号密码（HTTP/WS/TCP/SSH/MQTT）、SSH 命令历史和 SSH 连接历史保存在浏览器 `localStorage`，以明文存储。命令历史最多保留 1000 条，按主机、端口和用户名分组，可搜索、单条运行或删除、多选删除以及删除整个目标；运行一次只执行一条命令，执行前需确认，当前连接目标与命令归属不一致时禁止运行。连接历史只在 SSH 完整连接成功后保存 `{主机, 端口, 用户名}`、认证方式、主机指纹与代理配置（不含密码与私钥），最多保留 50 条，可按主机、用户名、端口或备注搜索、选择回填、单条删除或清空；可在历史条目中单独填写用途备注，该备注不参与连接配置，重复连接时保留。命令只在回车时从终端屏幕读取并记录，断开时未提交的输入不保存；无法可靠识别命令行时会跳过。为避免把 `cat > file`、heredoc 等顶格输入或全屏程序界面误记为历史命令，只有屏幕行非空、无前导空白且去掉尾部空白后以常见提示符结尾字符（`$` `#` `%` `>` `❯` `»` `➜` `]`）结尾时才建立提示符快照，全屏程序（vim、nano、less 等）在备用缓冲区期间的输入一律不记录；自定义提示符结尾不在上述字符内时，可在 SSH 连接参数的「自定义提示符结尾字符」中按字符补充（如 `: λ`），或把提示符调整为以预设字符结尾，否则该提示符下的命令不会被记录。请勿在命令或连接历史中保存不希望留在本机浏览器的数据。HTTP 当前表单的 Headers 和 Body 不会自动持久化，但会随你主动保存的请求集合（含 Multipart 字段、可能包含文件 Base64）与环境变量一起以明文写入浏览器 `localStorage`（键 `webutils.http.collections`），请勿在其中保存敏感信息。顶部「清除已保存凭据」会一键清除按目标记忆的 SSH 密码、MQTT 密码与各协议代理密码（不会清除 HTTP 请求集合与环境变量）；SSH 主机指纹信任库保存在本地服务 `~/.webutils/ssh_known_hosts.json`（按 `host:port` 索引，不含账号密码），浏览器、CLI 与 RPC 客户端共享，清除站点数据不受影响；`ssh.knownHosts` RPC 可只读查询。旧版存于浏览器 `localStorage` 的指纹会在对应目标首次连接时自动迁移到后端。SSH 与 MQTT 连接成功后可折叠或重新展开连接参数。HTTP 会话失效时，请求会自动新建会话并重试一次；新会话不保留旧会话的 Cookie。界面日志会隐藏内部会话 ID。

## 界面截图

| HTTP 请求与响应 | SSH 终端 | WebSocket 控制台 |
| --- | --- | --- |
| ![HTTP 控制台](docs/screenshots/http-request.png) | ![SSH 终端](docs/screenshots/ssh-terminal.png) | ![WebSocket 控制台](docs/screenshots/ws-console.png) |

## 下载安装

正式版本见 [GitHub Releases](https://github.com/liuchun2000/webutils/releases)。每个版本提供 6 个平台的归档包与 `checksums.txt`：

| 平台 | 架构 | 归档格式 |
| --- | --- | --- |
| Linux | amd64 / arm64 | `.tar.gz` |
| macOS | amd64 / arm64 | `.tar.gz` |
| Windows | amd64 / arm64 | `.zip` |

解压后直接运行 `webutils`（Windows 为 `webutils.exe`），无需额外依赖；可用 `shasum -a 256 -c checksums.txt` 校验下载文件。构建与发布流程见[贡献指南](CONTRIBUTING.md#发布流程)。

### 脚本安装

macOS / Linux：

```bash
curl -fsSL https://raw.githubusercontent.com/liuchun2000/webutils/main/install.sh | sh
# 或下载后指定版本与安装目录（默认最新正式版、~/.local/bin）
sh install.sh -v v0.1.0 -d ~/.local/bin
```

Windows（无需管理员权限，默认装到 `%LOCALAPPDATA%\Programs\webutils` 并加入用户 PATH）：

```bat
curl -fsSL -o install.bat https://raw.githubusercontent.com/liuchun2000/webutils/main/install.bat
.\install.bat
.\install.bat v0.1.0
```

两个脚本都会识别平台与架构、下载对应归档并校验 `checksums.txt` 中的 SHA-256 后安装二进制；校验失败（checksums 下载失败、缺少对应条目、哈希不匹配或本机无校验工具）会直接中止安装。PATH 处理不同：`install.sh` 不修改 shell 配置，安装目录不在 PATH 时只打印需要追加的 `export PATH=...` 行；`install.bat` 直接写入用户 PATH，新开终端生效。`WEBUTILS_VERSION` 与 `WEBUTILS_INSTALL_DIR` 环境变量可分别覆盖版本与安装目录（命令行参数优先）。安装后启动命令不变：`webutils -open`。

## 快速开始

从源码构建需 Go 1.27.5+（版本见 `.go-version` 与 `go.mod`）与 Node 20+。

```bash
make run           # 开发运行（需先 make web 构建前端一次）
make dev-web       # 前端热更新（Vite，/api 与 /ws 自动代理到 127.0.0.1:8421）
make build         # 构建单文件二进制 bin/webutils（内嵌前端）
make build VERSION=1.0.0          # 注入版本号（供 /api/info 与 WS info 返回）
./bin/webutils -open              # 默认端口 8421
./bin/webutils -port 9000 -open   # 指定端口
./bin/webutils -host 0.0.0.0      # 改绑定地址（默认仅回环）
WEBUTILS_PORT=9000 ./bin/webutils # 环境变量方式
```

启动日志会打印监听地址；绑定非回环地址时额外打印无鉴权警告。改前端时另开终端跑 `make dev-web`（Vite，默认 5173 端口），界面由 Vite 提供并热更新，`/api`、`/ws` 自动代理到后端，不需要重新构建 dist。

### 命令行参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-port` | `8421` | 监听端口，也可用环境变量 `WEBUTILS_PORT`（显式传 flag 时优先） |
| `-host` | `127.0.0.1` | 绑定地址。改成 `0.0.0.0` 会把服务暴露到局域网，与“数据不出本机”的前提相悖；绑定非回环地址时启动日志会打印无鉴权警告 |
| `-open` | `false` | 启动后用系统默认浏览器打开页面 |

## 架构

```
浏览器 SPA ──ws──> 网关(gateway) ──> 会话管理(session.Manager) ──> 协议驱动(Driver)
```

- `internal/session` — 统一会话抽象：Session 接口、Event 事件流、驱动注册表与自描述
- `internal/driverutil` — 驱动共用的超时上限与事件序列化辅助
- `internal/gateway` — WS RPC 网关：一个 WebSocket 承载所有会话的请求与事件推送
- `internal/server` — HTTP 服务组装：`/api/info`、`/ws` 挂载与内嵌静态资源（SPA 兜底）
- `internal/drivers/` — 协议驱动（http、tcp、udp、ws/wss、ssh、mqtt）
- `web/` — React + TS + Vite 前端，构建产物由 `assets_embed.go` 内嵌进二进制

## 线路协议（WS RPC）

```
客户端 → 服务端:  {"id":1,"method":"session.create","params":{"driver":"http","config":{}}}
服务端 → 客户端:  {"id":1,"ok":true,"result":{"sessionId":"http-1"}}
服务端推送:       {"event":"session.event","data":{...SessionEvent}}
```

已实现的 WS 方法：`ping`、`info`、`drivers.describe`、`session.create`、`session.send`、`session.close`、`ssh.knownHosts`；未知方法返回 `ok:false` 与 `unknown method: xxx`。`drivers.describe` 返回各驱动的 config 字段描述，供外部客户端自动发现配置契约。

另有一个只读 HTTP 接口 `GET /api/info`，返回 `{"name":"webutils","version":"0.1.0","protocolVersion":"1","drivers":[...]}`，`drivers` 为已注册驱动名（字母序），适合在不建 WS 连接时探活。外部客户端调用示例见 [RPC 示例](docs/rpc-examples.md) 与可直接运行的 [`examples/ws-rpc.mjs`](examples/ws-rpc.mjs)。

## 运行时行为

- **会话归属**：会话绑定到创建它的 WS 连接，连接断开时该连接名下的会话全部关闭。
- **被动断开**：SSH 远端退出或网络中断、WebSocket 远端关闭或心跳写失败、MQTT 断线（未开启自动重连）时，驱动上报一次 `close` 事件，会话管理器回收会话（后台资源一并释放），前端按钮复位为「连接」并在输出区 / 消息区顶部的状态条标注断开时间与原因；用户主动点「断开」不产生这条说明。MQTT 开启自动重连时不上报 `close`，改用链路事件 `{"linkState":"down"|"up"}` 只驱动状态条，会话与按钮保持。
- **前端重连**：WS 断开后前端每 1.5s 重连一次；断线时清空会话、流数据、帧记录、MQTT 消息、最后一次 HTTP 响应及其历史（以上均为运行时内存状态，`localStorage` 里的用户设置与密码按约定保留），仅保留事件日志；重连不会恢复旧会话。切换驱动、主动断开或代理配置变更时，同样会清理对应会话的运行时状态。注意这是浏览器与本地服务之间的 WS 断开；驱动侧的被动断开见上一条（MQTT 未开自动重连时会保留已收消息）。
- **HTTP 驱动**：每个会话持有独立 CookieJar，一次会话内自动携带 Cookie（会话惰性创建并常驻）；默认不跟随 3xx 重定向（面板可勾选跟随），原样返回时响应面板显示最终 URL；Headers 中的 `Host` 用于覆盖请求主机，同名头可传字符串数组以保留重复头；响应头以 `名称 -> 取值数组` 返回；响应体超过 4MB 截断并带 `truncated` 提示，传输中断导致读取不完整时带 `readError` 说明；二进制或非 UTF-8 响应（如 GBK 页面、图片、压缩数据）以 `binary: true` + `bodyBase64` 无损回传（此时 `body` 为空），响应面板默认以 Hex 预览并可切换为有损文本视图，支持按原始字节导出 Body 文件（文件名优先取 `Content-Disposition`，其次取 URL 末段）；`multipart` 字段数组存在时忽略 `body`，由驱动生成带 boundary 的表单体并覆盖 `Content-Type`（文件字段内容用 Base64 传原始字节，缺省类型 `application/octet-stream`）；请求带 `stream: true` 时先推送 `{"stream":"start",...}`（状态、Headers、最终 URL），响应体按 16KB 分块推送 `{"stream":"chunk","base64":"...","bytes":n}`，结束后仍推送一条完整 `Response` 事件作为权威结果并写入历史；默认超时 30s，面板与 RPC 均可设置 `timeoutMs`（最大 1 小时）；关闭会话会取消进行中的请求。
- **请求超时范围**：HTTP、TCP、UDP 的 `timeoutMs` 最大为 1 小时（统一由 `driverutil.ResolveTimeout` 校验与换算，TCP/UDP 拨号用 `driverutil.DetachedTimeout` 脱离网关 ctx 的 120s 上限）；UDP 的 `timeoutMs` 同时约束 DNS 解析/拨号与响应等待（默认 3s）；WebSocket 心跳 `heartbeatMs` 最大为 1 小时，设为 0 或负数可关闭心跳。
- **MQTT 驱动**：`keepAlive` 默认 60s（上限 3600s）；`cleanStart`（3.1/3.1.1 对应 CleanSession）、`keepAlive`、`sessionExpiryInterval`（仅 5.0，0 表示连接关闭即结束会话，4294967295 表示永不过期）、`autoReconnect` 均可通过 RPC 配置并在界面调整（`autoReconnect` 未传时 3.1/3.1.1 视为 `false`、5.0 视为 `true`）；界面还暴露 Broker、协议版本、Client ID、账号密码、跳过 TLS 校验与遗嘱消息。5.0 的 autopaho 没有关闭重连的开关，`autoReconnect:false` 由驱动用 `close` 语义等效实现——上报断开并取消连接 ctx，后台重连随主循环退出；服务端主动 DISCONNECT 走 `OnServerDisconnect`，同样纳入判定。发布支持文本或二进制载荷（`binary: true` + `base64`）；5.0 的发布与订阅支持 `properties`（`contentType`、`responseTopic`、`correlationData`、`messageExpiry`、`payloadFormat`、`userProperties`，订阅只支持 `userProperties`），收到含属性的消息时事件携带 `properties`；3.1/3.1.1 不支持属性，携带非空 `properties` 会返回错误。非 UTF-8 或含 NUL 的收发载荷以 `binary: true` + `base64` + `bytes` 表示。
- **保留条数**：事件日志 500 条，HTTP 响应历史 50 条，WebSocket 收发帧与 MQTT 消息各 1000 条，超出后丢最旧的。

## 新增一个协议驱动

后端只需实现并注册，前端按驱动声明表组装界面，端到端清单如下：

1. 在 `internal/drivers/<name>/` 实现 `session.Driver`（`Name()` + `Open()`），可选实现 `Describe()` 提供配置自描述，并补单测
2. 在 `cmd/webutils/main.go` 注册一行
3. 在 `web/src/drivers/registry.ts` 增加驱动声明（Console 组件、事件归约器、存储键前缀），并新建 Console 组件

详细契约（config / send / event 三段 JSON、代理接入、事件语义）见 [驱动开发指南](docs/driver-authoring.md)，线路协议见 [RPC 协议](docs/rpc-protocol.md)。安全边界、有意取舍与[私有漏洞披露](SECURITY.md#私有漏洞披露)见 [SECURITY.md](SECURITY.md)，贡献约定见 [CONTRIBUTING.md](CONTRIBUTING.md)，社区规范见 [行为准则](CODE_OF_CONDUCT.md)；提交问题与 PR 请使用仓库内置模板。

本项目采用 [Apache License 2.0](LICENSE)。

## 常见问题

- **为什么不设登录与 token？** 本项目定位为本机单用户工具，默认只监听 `127.0.0.1`；在回环接口上增加鉴权与 Origin 校验不提升实际隔离边界，详见 [SECURITY.md](SECURITY.md)。
- **凭据与 SSH 指纹保存在哪里？** 面板参数、密码与历史保存在浏览器 `localStorage`（便利存储，明文）；SSH 私钥与口令只在页面内存。SSH 指纹信任库保存在服务端 `~/.webutils/ssh_known_hosts.json`（0600 原子写），浏览器与 RPC 客户端共享；顶部「清除已保存凭据」可一键清除已保存密码。信任库文件损坏时 SSH 连接会直接报错，请手动修复或删除该文件后重连。
- **如何重置 SSH 主机信任？** 停止服务后删除 `~/.webutils/ssh_known_hosts.json` 再启动；指纹变更默认阻断，需显式确认后才更新。
- **UDP 为什么不能走代理？** HTTP CONNECT 无法承载 UDP，SOCKS5 UDP 需要独立的 UDP ASSOCIATE 流程，故 UDP 探测固定直连。

## 路线图

- 持续维护：依赖升级、发布自动化与跨平台兼容改进。
- 可选功能：更多调试效率增强。

## 测试

本地运行测试需 Go 1.27.5+（版本见 `.go-version` 与 `go.mod`）与 Node 20+。

### 后端单元测试

```bash
go test ./cmd/... ./internal/... .                                                        # 驱动、网关、服务与会话层单元测试
go test -race ./cmd/... ./internal/... .                                                  # 竞态检测（可选）
go test -coverprofile=coverage.out ./cmd/... ./internal/... . && go tool cover -func=coverage.out | tail -1  # 覆盖率报告
```

这里显式列出包而非 `./...`：安装前端依赖后 `web/node_modules` 内含第三方 Go 文件，显式列包可避免被扫描，且与 CI 保持一致。

### 前端检查与单元测试

```bash
cd web
npm ci            # 按 package-lock.json 安装依赖
npm run lint      # ESLint（推荐规则全量启用，存量违规以 warn 提示）
npm test          # vitest 单元测试
npm run build     # TypeScript 类型检查与 Vite 构建
```

### WS RPC 端到端冒烟

`cmd/e2etest` 使用与服务端相同的 WS 协议栈，依次执行 `ping` → `info` → 创建 HTTP 会话 → 请求 `/api/info` → 等待响应事件，需先启动服务：

```bash
make build                                        # 构建内嵌前端的 bin/webutils
./bin/webutils -port 18421                        # 终端 A：启动服务（默认 8421）
go run ./cmd/e2etest -url ws://127.0.0.1:18421/ws # 终端 B：输出 E2E PASS 即通过
```

`cmd/e2etest` 默认连接 `ws://127.0.0.1:8421/ws`，可用 `-url` 指定其他地址，HTTP 闭环目标地址会从 WS 地址自动推导。CI 在 push 与 PR 时执行上述检查、跨平台原生矩阵与 `govulncheck`，详见 [CONTRIBUTING.md](CONTRIBUTING.md)。
