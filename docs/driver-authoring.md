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

`type` 取值：`open`、`message`、`error`、`close`；`direction` 为 `out` / `in` / `none`（可省略）。`data` 的具体结构由各驱动自定义，前端据此渲染。

### 现有驱动速查

| 驱动 | config 要点 | send 要点 | event.data 要点 |
| --- | --- | --- | --- |
| `http` | `proxy` | `method`、`url`、`headers`、`body`、`timeoutMs` | `Response`：`status`、`statusText`、`headers`、`body`、`durationMs`、`finalUrl` |
| `tcp` | `proxy` | `host`、`port`、`timeoutMs` | `connected`、`message` |
| `udp` | 不使用 | `host`、`port`、`payload`、`timeoutMs` | `status`（`response`/`closed`/`inconclusive`/`error`）、`message`、`payload` |
| `ws` | `url`、`mode`、`headers`、`heartbeatMs`、`heartbeatMessage`、`heartbeatResponse`、`showHeartbeat`、`proxy` | `message` | `message`、`binary`、`heartbeat`、`frame` 事件记录收发帧 |
| `ssh` | `host`、`port`、`username`、`password`、`hostKeyFingerprint` 及扁平 `proxy*` 字段 | `type`（`resize` 时带 `cols`/`rows`）、`input` | `text` |
| `mqtt` | `url`、`version`、`clientId`、`username`、`password`、`cleanStart`、`keepAlive`、`skipTlsVerify`、`autoReconnect`、遗嘱字段、`proxy` | `action`（`subscribe`/`unsubscribe`/`publish`）、`topic`、`payload`、`subscribeQos`、`publishQos`、`retain` | `action`、`topic`、`payload`、`qos`、`retain`、`connected`、`linkState` |

代理配置统一使用 `netproxy.Config`（`internal/netproxy/netproxy.go`）：`type`（空/`direct`/`socks5`/`socks5h`/`http`/`https`）、`host`、`port`、`username`、`password`，在驱动 config 中以 `proxy` 字段嵌入。UDP 固定直连，不支持代理。

## 注册与测试

1. 在 `cmd/webutils/main.go` 的驱动注册表追加 `reg.Register(<pkg>.New())`，`reg.Names()` 会自动把新驱动加入 `/api/info` 与 WS `info` 的列表（字母序）。
2. 在 `internal/drivers/<name>/` 下编写驱动与单测，覆盖正常流程、代理、超时、被动断连；可参考 `internal/drivers/tcpdriver/tcpdriver_test.go` 与 `internal/drivers/wsdriver/wsdriver_test.go` 的测试注入模式。
3. 运行 `go test ./...`、`go vet ./...` 与 `make build` 验证。

## 前端接入清单

后端注册后，前端驱动下拉框会出现新名称，但界面不会自动适配；端到端支持还需：

1. `web/src/App.tsx`：在驱动选择分支中挂载新协议的 Console 组件。
2. `web/src/store.ts`：在 `onEvent` 的 `if (e.driver === ...)` 事件归约链中处理新驱动的 `message` / `error` / `close` 与断连清理。
3. 新建 `web/src/components/<Name>Console.tsx`：按三段时间线组装表单、发送动作和结果展示，复用 `web/src/lib/rpc.ts` 与 `web/src/lib/savedSettings.ts`。
4. `web/src/store.ts` 的 `AppState`：若新协议有专属运行时列表或连接状态，需增加对应字段与清理逻辑。
5. `README.md`：补充特性、配置与运行时行为说明。

当前 `/api/info` 只返回驱动名列表，不包含配置 schema；第三方驱动无法自带 UI，外部客户端也无法自动发现配置字段。
