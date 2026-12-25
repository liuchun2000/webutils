// SSH 主机密钥信任库：按 host:port 记录已信任的 SHA256 指纹。
// 首次连接自动记录（TOFU），后续连接校对该记录，指纹变更时由界面阻断并交由用户确认。
// 键不包含用户名/密码，因为主机密钥属于服务器而非账号。
import { normalizeHost } from './sshHistory'

const STORAGE_KEY = 'webutils.ssh.knownHosts'
const FINGERPRINT_RE = /SHA256:[A-Za-z0-9+/=]+/

export interface HostKeyChallenge {
  kind: 'first' | 'mismatch'
  actual: string
  expected?: string
}

interface KnownHostsStore {
  version: 1
  keys: Record<string, string>
}

export function knownHostKey(host: string, port: number): string {
  const normalizedPort = Number.isFinite(port) && port > 0 ? Math.trunc(port) : 22
  return `${normalizeHost(host)}:${normalizedPort}`
}

// parseHostKeyChallenge 从 sshdriver 的主机密钥校验错误中提取真实指纹与场景。
// 仅识别确定性的关键词与 SHA256 指纹格式，其他错误返回 null 交由调用方按普通错误展示。
export function parseHostKeyChallenge(message: string): HostKeyChallenge | null {
  const actual = FINGERPRINT_RE.exec(message)?.[0]
  if (!actual) return null
  if (message.includes('不匹配')) return { kind: 'mismatch', actual }
  if (message.includes('首次连接')) return { kind: 'first', actual }
  return null
}

export function loadKnownHosts(): Record<string, string> {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(STORAGE_KEY) ?? '{"version":1,"keys":{}}')
    if (!parsed || typeof parsed !== 'object') return {}
    const keys = (parsed as Partial<KnownHostsStore>).keys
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

export function findKnownFingerprint(host: string, port: number): string | null {
  return loadKnownHosts()[knownHostKey(host, port)] ?? null
}

// rememberHostKey 仅在首次自动信任或用户显式确认新指纹后调用，避免覆盖既有信任记录。
export function rememberHostKey(host: string, port: number, fingerprint: string): void {
  const keys = loadKnownHosts()
  keys[knownHostKey(host, port)] = fingerprint
  try {
    const store: KnownHostsStore = { version: 1, keys }
    localStorage.setItem(STORAGE_KEY, JSON.stringify(store))
  } catch {
    // 浏览器存储不可用时维持当前页面内的信任状态。
  }
}
