import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  loadSshConnectionHistory,
  saveSshConnectionHistory,
  upsertSshConnection,
} from './sshConnectionHistory'

function memoryStorage(): Storage {
  const data = new Map<string, string>()
  return {
    get length() { return data.size },
    clear: () => data.clear(),
    getItem: (key) => data.get(key) ?? null,
    key: (index) => Array.from(data.keys())[index] ?? null,
    removeItem: (key) => { data.delete(key) },
    setItem: (key, value) => { data.set(key, String(value)) },
  }
}

beforeEach(() => {
  vi.stubGlobal('localStorage', memoryStorage())
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('sshConnectionHistory', () => {
  it('strips passwords from stored records on load', () => {
    localStorage.setItem('webutils.ssh.connectionHistory', JSON.stringify({
      version: 1,
      records: [{
        id: '1', host: '10.0.0.1', port: 22, username: 'root', password: 'secret',
        hostKeyFingerprint: 'SHA256:AAA',
        proxy: { type: 'socks5h', host: '127.0.0.1', port: 1080, username: 'p', password: 'proxypass' },
        note: 'prod', createdAt: '2026-01-01', lastConnectedAt: '2026-01-02', connectCount: 3,
      }],
    }))
    const records = loadSshConnectionHistory()
    expect(records).toHaveLength(1)
    expect(records[0]).not.toHaveProperty('password')
    expect(records[0].proxy?.password).toBe('')
    expect(records[0].note).toBe('prod')
    expect(records[0].connectCount).toBe(3)
  })

  it('deduplicates by target and never persists passwords', () => {
    const connection = {
      host: '10.0.0.1', port: 22, username: 'root', hostKeyFingerprint: 'SHA256:AAA',
      proxy: { type: 'socks5h', host: '127.0.0.1', port: 1080, username: 'p', password: 'proxypass' },
    }
    const first = upsertSshConnection([], connection)
    expect(first).toHaveLength(1)
    expect(first[0].proxy?.password).toBe('')
    const second = upsertSshConnection(first, connection)
    expect(second).toHaveLength(1)
    expect(second[0].id).toBe(first[0].id)
    expect(second[0].connectCount).toBe(2)
    saveSshConnectionHistory(second)
    expect(localStorage.getItem('webutils.ssh.connectionHistory')).not.toContain('proxypass')
  })

  it('records authMethod without persisting private keys', () => {
    const records = upsertSshConnection([], {
      host: '10.0.0.1', port: 22, username: 'root', authMethod: 'privateKey',
      hostKeyFingerprint: 'SHA256:AAA',
    })
    expect(records[0].authMethod).toBe('privateKey')
    saveSshConnectionHistory(records)
    const reloaded = loadSshConnectionHistory()
    expect(reloaded[0].authMethod).toBe('privateKey')
    expect(reloaded[0]).not.toHaveProperty('privateKey')
  })

  it('treats legacy records without authMethod as password mode', () => {
    localStorage.setItem('webutils.ssh.connectionHistory', JSON.stringify({
      version: 1,
      records: [{
        id: '1', host: '10.0.0.1', port: 22, username: 'root',
        hostKeyFingerprint: 'SHA256:AAA',
        note: '', createdAt: '2026-01-01', lastConnectedAt: '2026-01-02', connectCount: 1,
      }],
    }))
    expect(loadSshConnectionHistory()[0].authMethod).toBeUndefined()
  })
})
