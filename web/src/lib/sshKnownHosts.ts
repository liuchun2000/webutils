// SSH 主机密钥校验与旧浏览器信任库迁移。
// 权威信任库由 sshdriver 维护在 ~/.webutils/ssh_known_hosts.json，这里只做
// 错误解析、查询键规范化与旧版 localStorage 记录的逐目标迁移。
// 键不包含用户名/密码，因为主机密钥属于服务器而非账号。
import { normalizeHost } from './sshHistory'

const LEGACY_STORAGE_KEY = 'webutils.ssh.knownHosts'
const FINGERPRINT_RE = /SHA256:[A-Za-z0-9+/=]+/
const CURRENT_RE = /current fingerprint:\s*(SHA256:[A-Za-z0-9+/=]+)/
const EXPECTED_RE = /previously trusted:\s*(SHA256:[A-Za-z0-9+/=]+)/

export interface HostKeyChallenge {
  kind: 'changed' | 'mismatch'
  actual: string
  expected?: string
}

export function knownHostKey(host: string, port: number): string {
  const h = normalizeHost(host)
  const display = h.includes(':') ? `[${h}]` : h
  const normalizedPort = Number.isFinite(port) && port > 0 ? Math.trunc(port) : 22
  return `${display}:${normalizedPort}`
}

// parseHostKeyChallenge 从 sshdriver 的校验错误中提取真实指纹与场景。
// 显式指纹不匹配返回 mismatch，信任库指纹变更返回 changed 并附带此前信任的指纹。
export function parseHostKeyChallenge(message: string): HostKeyChallenge | null {
  const actual = CURRENT_RE.exec(message)?.[1]
  if (!actual) return null
  if (message.includes('host key changed')) {
    const expected = EXPECTED_RE.exec(message)?.[1]
    return expected ? { kind: 'changed', expected, actual } : null
  }
  if (message.includes('host key mismatch')) return { kind: 'mismatch', actual }
  return null
}

export function loadLegacyKnownHosts(): Record<string, string> {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(LEGACY_STORAGE_KEY) ?? '{"version":1,"keys":{}}')
    if (!parsed || typeof parsed !== 'object') return {}
    const keys = (parsed as Partial<{ keys: unknown }>).keys
    if (!keys || typeof keys !== 'object' || Array.isArray(keys)) return {}
    const out: Record<string, string> = {}
    for (const [k, v] of Object.entries(keys)) {
      if (typeof v === 'string' && FINGERPRINT_RE.test(v)) out[k] = v
    }
    return out
  } catch {
    return {}
  }
}

// takeLegacyKnownHost 取出并移除单个目标的旧记录；空表时删除整个存储键。
export function takeLegacyKnownHost(host: string, port: number): string | null {
  const key = knownHostKey(host, port)
  const keys = loadLegacyKnownHosts()
  const fingerprint = keys[key] ?? null
  if (!fingerprint) return null
  delete keys[key]
  try {
    if (Object.keys(keys).length === 0) localStorage.removeItem(LEGACY_STORAGE_KEY)
    else localStorage.setItem(LEGACY_STORAGE_KEY, JSON.stringify({ version: 1, keys }))
  } catch {
    // 浏览器存储不可用时仅影响本地迁移标记，后端信任库不受影响。
  }
  return fingerprint
}
