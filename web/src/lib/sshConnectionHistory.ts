import type { ProxyConfig } from './proxy'
import { sshTarget } from './sshHistory'

export interface SshConnectionRecord {
  id: string
  host: string
  port: number
  username: string
  password: string
  hostKeyFingerprint: string
  proxy?: ProxyConfig
  /** 用户在历史连接条目中填写的用途备注，不参与连接配置 */
  note: string
  createdAt: string
  lastConnectedAt: string
  connectCount: number
}

interface ConnectionHistoryStore {
  version: 1
  records: SshConnectionRecord[]
}

const STORAGE_KEY = 'webutils.ssh.connectionHistory'
const MAX_RECORDS = 50

export function sshConnectionKey(host: string, port: number, username: string, password: string) {
  return JSON.stringify([sshTarget(host, port, username).key, password])
}

export function loadSshConnectionHistory(): SshConnectionRecord[] {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(STORAGE_KEY) ?? '{"version":1,"records":[]}')
    if (!parsed || typeof parsed !== 'object') return []
    const records = (parsed as Partial<ConnectionHistoryStore>).records
    if (!Array.isArray(records)) return []
    return records
      .filter(isRecord)
      .map((record) => ({ ...record, note: record.note ?? '' }))
      .slice(0, MAX_RECORDS)
  } catch {
    return []
  }
}

export function saveSshConnectionHistory(records: SshConnectionRecord[]) {
  try {
    const store: ConnectionHistoryStore = { version: 1, records: records.slice(0, MAX_RECORDS) }
    localStorage.setItem(STORAGE_KEY, JSON.stringify(store))
  } catch {
    // 浏览器存储不可用或空间不足时，保留当前页面内的历史。
  }
}

export function upsertSshConnection(
  records: SshConnectionRecord[],
  connection: Omit<SshConnectionRecord, 'id' | 'note' | 'createdAt' | 'lastConnectedAt' | 'connectCount'>,
): SshConnectionRecord[] {
  const key = sshConnectionKey(connection.host, connection.port, connection.username, connection.password)
  const now = new Date().toISOString()
  const existing = records.find((record) => sshConnectionKey(record.host, record.port, record.username, record.password) === key)
  if (!existing) {
    return [{
      ...connection,
      id: createId(),
      note: '',
      createdAt: now,
      lastConnectedAt: now,
      connectCount: 1,
    }, ...records].slice(0, MAX_RECORDS)
  }
  return [{
    ...existing,
    ...connection,
    lastConnectedAt: now,
    connectCount: existing.connectCount + 1,
  }, ...records.filter((record) => record.id !== existing.id)]
}

export function deleteSshConnection(records: SshConnectionRecord[], id: string) {
  return records.filter((record) => record.id !== id)
}

export function updateSshConnectionNote(records: SshConnectionRecord[], id: string, note: string) {
  const value = note.trim()
  return records.map((record) => record.id === id ? { ...record, note: value } : record)
}

function createId() {
  return globalThis.crypto?.randomUUID?.() ?? `${Date.now()}-${Math.random().toString(36).slice(2)}`
}

function isRecord(value: unknown): value is SshConnectionRecord {
  if (!value || typeof value !== 'object') return false
  const item = value as Partial<SshConnectionRecord>
  return typeof item.id === 'string'
    && typeof item.host === 'string'
    && typeof item.port === 'number' && Number.isInteger(item.port) && item.port >= 1 && item.port <= 65535
    && typeof item.username === 'string'
    && typeof item.password === 'string'
    && typeof item.hostKeyFingerprint === 'string'
    && typeof item.createdAt === 'string'
    && typeof item.lastConnectedAt === 'string'
    && typeof item.connectCount === 'number'
    && (item.note === undefined || typeof item.note === 'string')
    && (item.proxy === undefined || isProxy(item.proxy))
}

function isProxy(value: unknown): value is ProxyConfig {
  if (!value || typeof value !== 'object') return false
  const item = value as Partial<ProxyConfig>
  return typeof item.type === 'string'
    && typeof item.host === 'string'
    && typeof item.port === 'number'
    && typeof item.username === 'string'
    && typeof item.password === 'string'
}
