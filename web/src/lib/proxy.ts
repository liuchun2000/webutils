// 代理配置的前端契约，与后端 internal/netproxy.Config 对应。
export const PROXY_TYPES = ['socks5h', 'socks5', 'http', 'https'] as const

export interface ProxyConfig {
  type: string
  host: string
  port: number
  username: string
  password: string
}

// 表单里的端口用字符串保存（与现有 host/port 字段一致），提交时转成 number。
// enabled 是显式的启用开关：取消勾选后即使其余字段仍有值也不走代理。
export interface ProxyFormState {
  enabled: boolean
  type: string
  host: string
  port: string
  username: string
  password: string
}

export function proxyEnabled(p: ProxyFormState): boolean {
  return p.enabled
}

// 未勾选启用时返回 undefined（后端按直连/环境变量回退处理）。
// 勾选启用但主机为空时仍返回配置，让后端校验给出「proxy host is required」提示。
export function toProxyPayload(p: ProxyFormState): ProxyConfig | undefined {
  if (!proxyEnabled(p)) return undefined
  return {
    type: p.type || 'socks5h',
    host: p.host.trim(),
    port: Number(p.port) || 1080,
    username: p.username,
    password: p.password,
  }
}
