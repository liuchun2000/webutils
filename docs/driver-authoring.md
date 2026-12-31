# 驱动开发指南

新增一个协议驱动分为后端实现、注册、前端面板三部分。后端管线本身是插件式的，但交互界面目前仍由前端按驱动分支组装，因此「端到端新增协议」需要改动多处共享文件。

## 后端契约

所有驱动实现 `session.Driver`（`internal/session/registry.go`）：

```go
type Driver interface {
	Name() string
	Open(ctx context.Context, id string, cfg json.RawMessage, emit EventHandler) (Session, error)
}
```

`Open` 返回的 `Session` 实现 `ID() string`、`Driver() string`、`Send(ctx, data json.RawMessage) error`、`Close() error`（`internal/session/session.go`）。

- `id` 由 `session.Manager.Create` 生成，格式为 `<driver>-<递增序号>`，驱动应原样填入每条事件的 `SessionID`。
- `Open` 的 `ctx` 来自网关的 `session.create`，带 120s 上限；拨号 / 代理握手应显式收紧（参考 `netproxy.DefaultDialTimeout` 与各驱动的 `dialTimeout`）。
- `emit` 可在 `Open` 返回前调用，此时 `Manager` 会缓存早到事件，等 `open` 事件发布后再按序转发。
- `Send` 返回错误会作为 RPC 失败回给调用方；解析或业务层面的错误若需展示在面板中，应通过 `error` 事件上报并返回 `nil`（如 `httpdriver` 的做法）。
- 驱动判定连接已被动断开时上报一次 `EventClose`，`Manager` 会先转发该事件再回收会话并调用 `Close()`；主动 `session.close` 由 `Manager` 负责发 `close` 事件，驱动不要重复上报。

驱动可选实现 `session.Describer`（`Describe() session.Description`），返回名称、展示标签、config 字段描述与 `SupportsProxy`。`drivers.describe` RPC 会汇总所有驱动描述，供外部客户端（CLI / TUI）自动发现配置契约；前端表单仍由各 Console 组件定制，不强制从 schema 生成。通用代理字段可用 `session.ProxyConfigFields()` 组合。

## 三段 JSON 约定

驱动与前端之间有三段各自独立的 JSON 数据，互不混用：

| 阶段 | 入口 | 说明 |
| --- | --- | --- |
| config | `session.create.params.config` → `Open` 的 `cfg` | 连接建立所需的静态配置，如目标地址、认证、代理 |
| send | `session.send.params.data` → `Send` 的 `data` | 每次交互的动作与载荷，驱动自行解释 |
| event | `emit` 的 `session.Event.Data` | 驱动回推给前端的结果或通知，前端按 `type` + `driver` 解读 |

`session.Event` 的统一信封（`internal/session/session.go`）：

```json
{
  "sessionId": "http-1",
  "driver": "http",
  "type": "message",
  "direction": "in",
  "data": { "...": "驱动自定义" },
  "time": "2026-01-01T00:00:00Z"
}
```

`type` 取值：`open`、`message`、`frame`、`error`、`close`（与 `internal/session/session.go` 的 `Event*` 常量一致）；`direction` 为 `out` / `in` / `none`（可省略）。`data` 的具体结构由各驱动自定义，前端据此渲染。

### 现有驱动速查

| 驱动 | config 要点 | send 要点 | event.data 要点 |
| --- | --- | --- | --- |
| `http` | `proxy`、`followRedirects`（默认 `false`）、`skipTlsVerify`（默认 `false`） | `method`、`url`、`headers`（值为字符串或字符串数组以支持重复头；`Host` 用于覆盖请求主机）、`body`，或 `multipart`（字段数组：`name` + `value`，文件字段带 `fileName` 与 `base64`（可选）和 `contentType`；存在时忽略 `body` 且由驱动覆盖 `Content-Type`）、`timeoutMs`、`stream`（开启后先推 `{"stream":"start",...}` 与若干 `{"stream":"chunk","base64":"...","bytes":n}`，最后仍推完整 `Response`） | `Response`：`status`、`statusText`、`headers`（`名称 -> []string`）、`body`（文本响应）、`binary`、`bodyBase64`（二进制/非 UTF-8 响应，`body` 为空）、`sizeBytes`、`durationMs`、`finalUrl`、`truncated`、`readError`（响应体读取失败时） |
| `tcp` | `proxy` | `host`、`port`、`timeoutMs` | `connected`、`message` |
| `udp` | 不使用 | `host`、`port`、`timeoutMs`，载荷用 `payload`（文本）或 `binary:true` + `base64`（原始字节） | `status`（`response`/`closed`/`inconclusive`/`error`）、`message`、`payload`（文本响应）或 `binary`、`base64`、`bytes`（二进制响应） |
| `ws` | `url`、`mode`、`headers`、`heartbeatMs`、`heartbeatMessage`、`heartbeatResponse`、`showHeartbeat`、`skipTlsVerify`、`proxy` | `message`（文本帧），或 `binary:true` + `base64`（二进制帧） | `message`、`binary`、`heartbeat`、`base64`（二进制时）、`frame` 事件记录收发帧 |
| `ssh` | `host`、`port`、`username`、`authMethod`（`password`（缺省）/ `privateKey` / `agent`）、`password`、`privateKey`、`privateKeyPassphrase`、`hostKeyFingerprint`、`proxy`（支持扁平 `proxy*` 字段） | `type`（`resize` 时带 `cols`/`rows`）、`input` | `text` |
| `mqtt` | `url`、`version`、`clientId`、`username`、`password`、`cleanStart`、`keepAlive`、`sessionExpiryInterval`（仅 5.0）、`skipTlsVerify`、`autoReconnect`、遗嘱字段、`proxy` | `action`（`subscribe`/`unsubscribe`/`publish`）、`topic`、载荷用 `payload` 或 `binary:true` + `base64`、`subscribeQos`、`publishQos`、`retain`、`properties`（仅 5.0：`contentType`、`responseTopic`、`correlationData`、`messageExpiry`、`payloadFormat`、`userProperties`；订阅只支持 `userProperties`） | `action`、`topic`、载荷字段（`payload` 或 `binary`/`base64`/`bytes`）、`qos`、`retain`、`properties`（5.0 收到或发出属性时）、`connected`、`linkState` |

代理配置统一使用 `netproxy.Config`（`internal/netproxy/netproxy.go`）：`type`（空/`direct`/`socks5`/`socks5h`/`http`/`https`）、`host`、`port`、`username`、`password`，在驱动 config 中以 `proxy` 字段嵌入。UDP 固定直连，不支持代理。

超时规则统一使用 `internal/driverutil`：`ResolveTimeout(timeoutMs, fallback)` 校验上限并解析默认值，`DetachedTimeout(ctx, d)` 为需要脱离网关 120s ctx 的拨号/请求派生独立限时 ctx；各驱动只提供自己的默认超时（HTTP 30s、TCP 5s、UDP 3s）。重试目前仅 MQTT 自动重连由客户端库实现，没有跨驱动共享的重试抽象。

## 注册与测试

1. 在 `cmd/webutils/main.go` 的驱动注册表追加 `reg.Register(<pkg>.New())`，`reg.Names()` 会自动把新驱动加入 `/api/info` 与 WS `info` 的列表（字母序）。
2. 在 `internal/drivers/<name>/` 下编写驱动与单测，覆盖正常流程、代理、超时、被动断连；可参考 `internal/drivers/tcpdriver/tcpdriver_test.go` 与 `internal/drivers/wsdriver/wsdriver_test.go` 的测试注入模式。
3. 运行 `go test ./...`、`go vet ./...` 与 `make build` 验证。

## 前端接入清单

后端注册后，前端驱动下拉框会出现新名称；端到端支持还需：

1. `web/src/drivers/registry.ts`：新增一项驱动声明（id、label、布局、Console 组件、事件归约器、存储键前缀）。`App.tsx` 与 `store.ts` 都从此声明表读取，不再按驱动名硬编码分支。
2. 新建 `web/src/components/<Name>Console.tsx`：按三段时间线组装表单、发送动作和结果展示，复用 `web/src/lib/rpc.ts` 与 `web/src/lib/savedSettings.ts`。
3. `web/src/lib/eventReducer.ts`：若新协议的事件语义无法由现有归约器覆盖，补充纯函数归约器，并在 `web/src/lib/eventReducer.test.ts` 中覆盖关键状态转换。
4. `README.md`：补充特性、配置与运行时行为说明。

前端面板仍由各 Console 组件按协议定制，不由后端 config schema 自动生成；`drivers.describe` 面向外部客户端与文档化配置契约。
