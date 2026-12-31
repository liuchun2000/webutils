# WS RPC 调用示例

所有消息均为 JSON 文本帧，完整契约见 [RPC 协议](rpc-protocol.md)。外部客户端与前端共用同一套接口。

## 1. HTTP 探活（无需 WS）

```bash
curl -s http://127.0.0.1:8421/api/info
# {"name":"webutils","version":"0.1.0","protocolVersion":"1","drivers":["http","mqtt","ssh","tcp","udp","ws"]}
```

## 2. 运行 Node.js 示例

Node 22+ 内置 `WebSocket`，无需安装依赖。先启动服务，再执行：

```bash
./bin/webutils -port 8421
node examples/ws-rpc.mjs ws://127.0.0.1:8421/ws
```

示例依次执行 `ping` → `info` → `drivers.describe` → 创建 HTTP 会话 → 请求本机 `/api/info` → 打印 `session.event` → `session.close`，可作为编写其他语言客户端的参考。

## 3. 原始 JSON 帧顺序

连接 `ws://127.0.0.1:8421/ws` 后，客户端发送带自增 `id` 的请求，并忽略无 `id` 的 `session.event` 推送：

```jsonl
{"id":1,"method":"ping","params":{}}
{"id":2,"method":"info","params":{}}
{"id":3,"method":"session.create","params":{"driver":"http","config":{}}}
{"id":4,"method":"session.send","params":{"sessionId":"http-1","data":{"method":"GET","url":"http://127.0.0.1:8421/api/info","timeoutMs":5000}}}
{"id":5,"method":"session.close","params":{"sessionId":"http-1"}}
```

`session.send` 的 RPC 响应在驱动完成该次提交后返回，响应内容与流式分块通过事件推送，调用方应在发送请求的同时监听 `session.event`：

```json
{"event":"session.event","data":{"sessionId":"http-1","driver":"http","type":"message","direction":"in","data":{"status":200,"body":"...","finalUrl":"http://127.0.0.1:8421/api/info","truncated":false},"time":"2026-12-25T12:00:00Z"}}
```

各驱动的 `config`、`data` 与事件载荷字段可通过 `drivers.describe` 自发现，也可查阅 [驱动开发指南](driver-authoring.md)。`session.send` 的 `data` 带 `"stream":true` 时，HTTP 驱动会先推送 `{"stream":"start",...}` 与多条 `{"stream":"chunk","base64":"...","bytes":n}`，最后推送一条不带 `stream` 的完整响应事件。注意 `session.send` 与 `session.close` 只能由创建该会话的同一条 WS 连接调用，否则返回 `session access denied`。
