# RPC 线路协议

前端与本地服务的通信由 HTTP 探活接口和一条 WebSocket 连接组成。实现见 `internal/server/server.go`、`internal/gateway/gateway.go` 与 `web/src/lib/rpc.ts`。

## HTTP 接口

`GET /api/info`（只读，不需要 WS 连接）：

```json
{"name":"webutils","version":"0.1.0","protocolVersion":"1","drivers":["http","mqtt","ssh","tcp","udp","ws"]}
```

`version` 由构建时 `-ldflags -X main.version=<版本>` 注入，默认值 `0.1.0`；`protocolVersion` 为线路协议版本；`drivers` 为已注册驱动名，按字母序排列。

## WebSocket 连接

连接地址：`ws://<host>:<port>/ws`（跟随页面协议，HTTPS 时用 `wss://`）。

所有消息均为 JSON 文本帧，分为请求、响应、推送三类：

```json
// 客户端请求
{"id":1,"method":"session.create","params":{"driver":"http","config":{}}}

// 服务端响应（成功）
{"id":1,"ok":true,"result":{"sessionId":"http-1"}}

// 服务端响应（失败）
{"id":1,"ok":false,"error":"unknown method: xxx"}

// 服务端推送
{"event":"session.event","data":{"sessionId":"http-1","driver":"http","type":"message","direction":"in","data":{},"time":"2026-01-01T00:00:00Z"}}
```

`id` 为 `uint64`，由客户端分配并在响应中原样带回；`params` 与 `result` 为 JSON 对象；`error` 非空时表示调用失败。服务端按请求并发处理，写出由连接级互斥锁串行化；客户端通过匹配 `id` 关联响应，通过 `event` 字段区分推送。

### 方法清单

| 方法 | params | result | 说明 |
| --- | --- | --- | --- |
| `ping` | 无 | `{"pong":true}` | 探活 |
| `info` | 无 | `{"version":"...","protocolVersion":"1","drivers":[...]}` | 与 `/api/info` 同源的服务端信息 |
| `drivers.describe` | 无 | `{"drivers":[{"name":"http","label":"HTTP/HTTPS","config":[...],"supportsProxy":true}]}` | 返回各驱动 config 字段描述，供外部客户端自动发现配置契约 |
| `ssh.knownHosts` | 无 | `{"keys":{"host:port":"SHA256:..."}}` | 只读返回 SSH 主机指纹信任库（服务端 `~/.webutils/ssh_known_hosts.json`），键已规范化 |
| `session.create` | `{"driver":"http","config":{...}}` | `{"sessionId":"http-1"}` | 创建会话，`config` 结构见驱动开发指南 |
| `session.send` | `{"sessionId":"http-1","data":{...}}` | `{"sent":true}` | 提交一次交互，`data` 由驱动解释 |
| `session.close` | `{"sessionId":"http-1"}` | `{"closed":true}` | 主动关闭并回收会话 |

未知方法返回 `{"ok":false,"error":"unknown method: <method>"}`。方法由 `Gateway.handlers` 注册表按方法名分派，新增方法只需在注册表追加一项。

## 会话事件推送

`event` 固定为 `session.event`，`data` 为统一事件信封（定义见 `internal/session/session.go`）：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `sessionId` | string | 会话 ID，格式 `<driver>-<序号>` |
| `driver` | string | 驱动名 |
| `type` | string | `open` / `message` / `error` / `close` / `frame`（`frame` 由 WS 驱动上报） |
| `direction` | string | `out` / `in` / `none`，可省略 |
| `data` | object | 驱动自定义载荷，见驱动开发指南 |
| `time` | string | RFC3339 时间戳 |

### 连接与生命周期语义

- **会话归属**：每个会话记录创建它的 WS 连接 ID；`session.send` / `session.close` 只能由同一连接调用，否则返回 `session access denied`。WS 连接断开时，该连接名下的全部会话会被关闭并释放资源。
- **主动关闭**：`session.close` 会触发一条 `close` 事件，用于前端复位按钮；驱动无需再上报 `close`。
- **被动断开**：驱动检测到远端退出或链路中断时上报一次 `close`，`Manager` 先转发事件再回收会话。MQTT 开启自动重连时不上报 `close`，改以 `{"linkState":"down"|"up"}` 的 `message` 事件驱动状态条，会话与按钮保持；驱动在重连成功后重新下发该会话已订阅的主题。
- **早到事件**：驱动在 `Open` 返回前发出的事件由 `Manager` 暂存，在 `open` 事件之后按序转发。
- **SSH 主机密钥**：`config.hostKeyFingerprint` 非空时严格比对，通过后登记到共享信任库；为空时按 TOFU 自动记住首次指纹，变更时返回 `SSH host key changed; previously trusted: <旧指纹>; current fingerprint: <新指纹>` 并拒绝连接，显式传入新指纹可完成更新；指纹不匹配返回 `SSH host key mismatch; current fingerprint: <指纹>`；信任库文件损坏或版本不受支持时直接返回错误，不会静默重新信任。
- **WS 帧类型**：`session.send` 的 `data` 默认 `{"message":"..."}` 发送文本帧；`{"binary":true,"base64":"..."}` 发送二进制帧（`base64` 为标准 Base64，可为空帧）。二进制帧的 `frame` 与 `message` 事件（`out`/`in`）均带 `binary:true`、`base64` 与 `bytes`（仅 `frame`），前端按 `base64: ...` 展示。

## 限制与超时

- 单个 WS 帧读上限 32MB；每次 RPC 调用的服务端 ctx 上限为 120s，HTTP/TCP 请求带 `timeoutMs` 时由驱动派生独立 ctx，最长可到 1 小时。
- 服务端每 54s 发送一次 WebSocket Ping，60s 未收到 Pong 则判定连接失效。
- 前端在 WS 断开后每 1.5s 重连一次；断线时清空运行时会话与流数据，不恢复旧会话（浏览器本地保存的设置与凭据按约定保留）。
- 驱动侧的超时各不相同：HTTP 默认 30s、TCP 默认 5s、UDP 默认 3s，HTTP / TCP / UDP 的 `timeoutMs` 与 WS 的 `heartbeatMs` 上限均为 1 小时（统一由 `driverutil.ResolveTimeout` 校验与换算）；UDP 的 `timeoutMs` 同时约束 DNS 解析/拨号与响应等待。
- HTTP 的响应事件 `data.headers` 为 `名称 -> []string`；请求 `data.headers` 的值可为字符串或字符串数组，用于保留重复头。二进制或非 UTF-8 响应体返回 `binary: true` 与 `bodyBase64`（原始字节的 Base64，`body` 为空），`sizeBytes` 为实际收到的响应体字节数。请求可带 `multipart` 字段数组（`name`、文本 `value`，或文件 `fileName` + `base64`/`contentType`）构造 `multipart/form-data`：存在时忽略 `body`，`Content-Type` 由驱动生成并覆盖手填值。请求可带 `stream: true` 开启流式响应：响应头到达时先推送 `{"stream":"start","status":200,"statusText":"200 OK","headers":{...},"finalUrl":"..."}`，随后按约 16KB 分块推送 `{"stream":"chunk","base64":"...","bytes":16384}`（内容始终 Base64，避免分块切断 UTF-8），结束时仍推送一条不带 `stream` 字段的完整 `Response` 事件（含 `body` / `bodyBase64`、`sizeBytes`、`durationMs`、`truncated`、`readError`），作为权威结果；流式分块与最终响应同受 4MB 上限约束。HTTP 会话关闭（`session.close` 或 WS 断开）会取消该会话进行中的请求。
- UDP 探测请求载荷用 `payload`（文本）或 `binary: true` + `base64`（原始字节）；响应事件中文本响应带 `payload`，非 UTF-8 或含 NUL 的响应带 `binary: true`、`base64` 与 `bytes`（不含 `payload`）。
- MQTT 的 `publish` 在 3.1/3.1.1 与 5.0 都支持 `binary: true` + `base64` 载荷；5.0 的 `subscribe` / `publish` 支持 `properties` 对象（`contentType`、`responseTopic`、`correlationData`、`messageExpiry`、`payloadFormat`、`userProperties: [{key,value}]`，订阅只支持 `userProperties`），收到含属性的消息时事件带同一结构的 `properties`；3.1/3.1.1 携带非空 `properties` 返回错误。所有收发消息事件都带 `bytes`，二进制消息以 `binary: true` + `base64` 表示（不含 `payload`）。
- 错误文案统一为英文（校验失败、连接失败、事件 `error` 载荷等）；界面标签与协议名仍为中文展示。

`cmd/e2etest` 提供了一条基于同一协议栈的最小冒烟测试（ping → info → 创建 HTTP 会话 → 请求 `/api/info` → 等待事件），默认连接 `ws://127.0.0.1:8421/ws`，可用 `-url` 指定其他地址，HTTP 闭环目标从 WS 地址推导。
