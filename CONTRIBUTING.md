# 贡献指南

## 开发与验证

构建要求：Go 1.27.5+（版本见 `.go-version` 与 `go.mod`）、Node 20+。

```bash
make web                       # 构建前端（需 Node 20+，npm ci && npm run build）
make run                       # 本地运行后端（go run ./cmd/webutils -open）
make build                     # 构建内嵌前端的单文件二进制 bin/webutils
make build VERSION=1.0.0       # 注入版本号（供 /api/info 与 WS info 返回）

go test ./cmd/... ./internal/... .               # 后端单元测试（标准库 testing）
go test -race ./cmd/... ./internal/... .         # 竞态检测
go test -coverprofile=coverage.out ./cmd/... ./internal/... . && go tool cover -func=coverage.out | tail -1  # 覆盖率报告
go vet ./cmd/... ./internal/... .                # 静态检查
gofmt -l .                                       # 格式化检查（应无输出）
cd web && npm run lint                           # 前端 ESLint 检查
cd web && npm test                               # 前端单元测试（vitest）
cd web && npm run dev                            # 前端热更新，/api 与 /ws 代理到 127.0.0.1:8421
go run ./cmd/e2etest -url ws://127.0.0.1:8421/ws # WS RPC 端到端冒烟，需服务已运行
```

显式列出 Go 包而非 `./...`，避免 `web/node_modules` 内自带的第三方 Go 文件被扫入；完整的本地测试步骤见 [README.md](README.md#测试)。

CI（`.github/workflows/ci.yml`）在 push 与 PR 时执行：

- Go 原生矩阵（linux / macOS / windows × amd64 / arm64）：格式、vet、单测与覆盖率、构建；覆盖率报告作为 `go-coverage` 构建产物上传
- 前端 ESLint、构建与单测（ESLint 配置见 `web/eslint.config.js`，推荐规则全量启用，存量违规以 warn 提示，其余为 error）
- 启动内嵌前端的单文件二进制并运行 `cmd/e2etest` WS RPC 端到端冒烟
- `govulncheck` 漏洞扫描；`.github/dependabot.yml` 每周检查 Go 模块、前端 npm 与 GitHub Actions 依赖更新

测试与 lint 依赖直接在 `web/package.json` 的 `devDependencies` 与 `web/package-lock.json` 中维护，本文件只说明运行方式。

## 发布流程

版本号遵循语义化版本，与 `cmd/webutils/main.go` 的默认 `version` 和 `Makefile` 的 `VERSION` 保持一致。

1. 更新 `CHANGELOG.md`，将本版本条目从「未发布」移到对应版本号下。
2. 本地预检发布配置与产物：`goreleaser release --snapshot --clean --skip=publish`（需 Go 1.27.5+ 与 Node 20+，产物输出到 `dist/`）。
3. 在 `main` 上打标签并推送：`git tag vX.Y.Z && git push origin vX.Y.Z`。
4. 标签推送会触发 `.github/workflows/release.yml`：校验后端与前端后由 GoReleaser（配置见 `.goreleaser.yaml`）构建前端、六平台二进制、归档与 `checksums.txt`，并创建 GitHub Release；带 `-rc` 等后缀的标签自动标记为预发布。

## 代码约定

- **优先级**：正确性 > 安全性 > 保持现有架构一致性 > 最小修改 > 可维护性 > 性能优化。
- **复用优先**：优先使用已有接口、工具、组件、测试与配置；如现有能力不能满足需求，先说明原因再新增实现。
- **注释语言**：代码标识符用英文，注释用中文。
- **注释内容**：开发阶段的注释只描述现状（作用、结构、关键决策「为什么这样写」），不体现代码变化过程；维护阶段才在注释中补充变更原因与过程。改动前先与维护者确认所处阶段。
- **关键流程**：复杂业务处理的关键步骤与需要注意的分支应写提醒式注释，且与代码流程保持一致。

## 新增协议驱动

后端实现 `session.Driver` 并在 `cmd/webutils/main.go` 注册；带交互界面的协议还需要在 `web/src/drivers/registry.ts` 增加驱动声明，并按 [驱动开发指南](docs/driver-authoring.md) 补齐事件归约与 Console 组件。线路协议见 [RPC 协议](docs/rpc-protocol.md)。

## 安全边界

本项目定位为本地个人工具：默认只监听 `127.0.0.1`，不做鉴权与 WS Origin 校验，这是有意取舍。请勿在 PR 中添加 token 鉴权或 Origin 白名单；相关边界见 [SECURITY.md](SECURITY.md#定位与设计边界)。发现越出设计边界的真实安全缺陷时，按 [私有漏洞披露流程](SECURITY.md#私有漏洞披露) 私下报告，不要开公开 Issue。

## 社区规范

参与讨论与提交贡献即表示遵守 [贡献者行为准则](CODE_OF_CONDUCT.md)。提交缺陷报告、功能建议与 PR 时请使用仓库内置模板（`.github/ISSUE_TEMPLATE/` 与 `.github/PULL_REQUEST_TEMPLATE.md`），并先核对 [SECURITY.md](SECURITY.md) 的设计边界与路线图，避免重复议题。
