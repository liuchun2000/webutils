# 贡献指南

## 开发与验证

构建要求：Go 1.27.5+（版本见 `.go-version` 与 `go.mod`）、Node 20+。

```bash
make web                       # 构建前端（需 Node 20+，npm ci && npm run build）
make run                       # 本地运行后端（go run ./cmd/webutils -open）
make build                     # 构建内嵌前端的单文件二进制 bin/webutils
make build VERSION=1.0.0       # 注入版本号（供 /api/info 与 WS info 返回）

go test ./...                  # 后端单元测试（标准库 testing）
go vet ./...                   # 静态检查
gofmt -l .                     # 格式化检查（应无输出）
cd web && npm test             # 前端单元测试（vitest）
cd web && npm run dev          # 前端热更新，/api 与 /ws 代理到 127.0.0.1:8421
go run ./cmd/e2etest -url ws://127.0.0.1:8421/ws   # WS RPC 端到端冒烟
```

CI（`.github/workflows/ci.yml`）在 push 与 PR 时执行上述格式、vet、Go 测试、前端构建与前端测试。测试依赖直接在 `web/package.json` 的 `devDependencies` 与 `web/package-lock.json` 中维护，本文件只说明运行方式。

## 代码约定

- **优先级**：正确性 > 安全性 > 保持现有架构一致性 > 最小修改 > 可维护性 > 性能优化。
- **复用优先**：优先使用已有接口、工具、组件、测试与配置；如现有能力不能满足需求，先说明原因再新增实现。
- **注释语言**：代码标识符用英文，注释用中文。
- **注释内容**：开发阶段的注释只描述现状（作用、结构、关键决策「为什么这样写」），不体现代码变化过程；维护阶段才在注释中补充变更原因与过程。改动前先与维护者确认所处阶段。
- **关键流程**：复杂业务处理的关键步骤与需要注意的分支应写提醒式注释，且与代码流程保持一致。

## 新增协议驱动

后端实现 `session.Driver` 并在 `cmd/webutils/main.go` 注册；带交互界面的协议还需要在 `web/src/drivers/registry.ts` 增加驱动声明，并按 [驱动开发指南](docs/driver-authoring.md) 补齐事件归约与 Console 组件。线路协议见 [RPC 协议](docs/rpc-protocol.md)。

## 安全边界

本项目定位为本地个人工具：默认只监听 `127.0.0.1`，不做鉴权与 WS Origin 校验，这是有意取舍。请勿在 PR 中添加 token 鉴权或 Origin 白名单；相关边界见 [SECURITY.md](SECURITY.md)。
