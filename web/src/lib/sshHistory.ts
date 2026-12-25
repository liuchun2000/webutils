export interface SshCommandRecord {
  id: string
  targetKey: string
  targetLabel: string
  hostFingerprint: string
  command: string
  createdAt: string
}

const STORAGE_KEY = 'webutils.ssh.commandHistory'
const MAX_RECORDS = 1000

export function sshTarget(host: string, port: number, username: string) {
  const normalizedHost = normalizeHost(host)
  const normalizedUser = username.trim()
  const normalizedPort = Number.isFinite(port) && port > 0 ? Math.trunc(port) : 22
  const targetKey = JSON.stringify([normalizedHost, normalizedPort, normalizedUser])
  const displayHost = normalizedHost.includes(':') && !normalizedHost.startsWith('[') ? `[${normalizedHost}]` : normalizedHost
  return {
    key: targetKey,
    label: `${normalizedUser ? `${normalizedUser}@` : ''}${displayHost}:${normalizedPort}`,
  }
}

export function parseSshHistory(source: string | null): SshCommandRecord[] {
  try {
    const parsed: unknown = JSON.parse(source ?? '[]')
    if (!Array.isArray(parsed)) return []
    return parsed.filter(isRecord).slice(0, MAX_RECORDS)
  } catch {
    return []
  }
}

export function loadSshHistory(): SshCommandRecord[] {
  try {
    return parseSshHistory(localStorage.getItem(STORAGE_KEY))
  } catch {
    return []
  }
}

export function saveSshHistory(records: SshCommandRecord[]) {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(records.slice(0, MAX_RECORDS)))
  } catch {
    // 浏览器存储不可用或空间不足时，保留当前页面内的历史。
  }
}

export function appendSshCommand(
  records: SshCommandRecord[],
  target: { key: string; label: string },
  fingerprint: string,
  command: string,
): SshCommandRecord[] {
  const value = command.trim()
  if (!value) return records
  const latestForTarget = records.find((record) => record.targetKey === target.key)
  if (latestForTarget?.command === value) return records
  const next = [{
    id: `${Date.now()}-${Math.random().toString(36).slice(2)}`,
    targetKey: target.key,
    targetLabel: target.label,
    hostFingerprint: fingerprint,
    command: value,
    createdAt: new Date().toISOString(),
  }, ...records].slice(0, MAX_RECORDS)
  return next
}

export function deleteSshHistory(records: SshCommandRecord[], ids: Set<string>) {
  return records.filter((record) => !ids.has(record.id))
}

export function deleteSshTargetHistory(records: SshCommandRecord[], targetKey: string) {
  return records.filter((record) => record.targetKey !== targetKey)
}

export function normalizeHost(host: string) {
  const value = host.trim().replace(/^\[|\]$/g, '')
  return value.includes(':') ? value.toLowerCase() : value.toLowerCase().replace(/\.$/, '')
}

function isRecord(value: unknown): value is SshCommandRecord {
  if (!value || typeof value !== 'object') return false
  const item = value as Partial<SshCommandRecord>
  return typeof item.id === 'string'
    && typeof item.targetKey === 'string'
    && typeof item.targetLabel === 'string'
    && typeof item.hostFingerprint === 'string'
    && typeof item.command === 'string'
    && typeof item.createdAt === 'string'
}
