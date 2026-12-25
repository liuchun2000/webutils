## 变更摘要

<!-- 用一两句话说明本次改动与其动机 -->

## 变更类型

- [ ] 缺陷修复（fix）
- [ ] 新功能（feat）
- [ ] 文档 / 示例（docs）
- [ ] 构建 / CI / 依赖（build / ci / chore）
- [ ] 重构（refactor，不改变外部行为）

## 关联 Issue

<!-- 例如 Closes #123；无关联 Issue 时删除本段 -->

## 验证

- [ ] `gofmt -l .` 无输出
- [ ] `go vet ./cmd/... ./internal/... .` 通过
- [ ] `go test ./cmd/... ./internal/... .` 通过
- [ ] `cd web && npm run lint && npm test && npm run build` 通过（如涉及前端）
- [ ] 已按需要更新 [CHANGELOG.md](../CHANGELOG.md) 与相关文档
- [ ] 已确认不破坏现有接口与配置约定（见 [CONTRIBUTING.md](../CONTRIBUTING.md)）

## 安全与隐私

- [ ] 提交内容不含真实凭据、私钥或内网地址，日志与示例已脱敏
- [ ] 未引入与本工具本机单用户定位冲突的鉴权或 Origin 白名单（见 [SECURITY.md](../SECURITY.md#定位与设计边界)）
- [ ] 若涉及安全行为变更，已按 [私有漏洞披露流程](../SECURITY.md#私有漏洞披露) 先行沟通

## 社区约定

- [ ] 已阅读并遵守 [贡献者行为准则](../CODE_OF_CONDUCT.md)
