import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  appendSshCommand,
  deleteSshHistory,
  deleteSshTargetHistory,
  loadSshHistory,
  normalizeHost,
  parseSshHistory,
  saveSshHistory,
  sshTarget,
  type SshCommandRecord,
} from './sshHistory'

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

function record(overrides: Partial<SshCommandRecord> = {}): SshCommandRecord {
  return {
    id: '1',
    targetKey: '["10.0.0.1",22,"root"]',
    targetLabel: 'root@10.0.0.1:22',
    hostFingerprint: 'SHA256:AAA',
    command: 'ls -la',
    createdAt: '2026-01-01T00:00:00.000Z',
    ...overrides,
  }
}

beforeEach(() => {
  vi.stubGlobal('localStorage', memoryStorage())
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('normalizeHost', () => {
  it('lowercases, removes brackets and trailing dots', () => {
    expect(normalizeHost('  Example.COM. ')).toBe('example.com')
    expect(normalizeHost('[2001:DB8::1]')).toBe('2001:db8::1')
  })
})

describe('sshTarget', () => {
  it('builds a stable key and a display label', () => {
    expect(sshTarget('Example.COM.', 22, ' root ')).toEqual({
      key: '["example.com",22,"root"]',
      label: 'root@example.com:22',
    })
  })

  it('wraps IPv6 hosts for display and falls back to port 22 for invalid ports', () => {
    expect(sshTarget('2001:db8::1', 2222, '')).toEqual({
      key: '["2001:db8::1",2222,""]',
      label: '[2001:db8::1]:2222',
    })
    expect(sshTarget('10.0.0.1', Number.NaN, 'admin').label).toBe('admin@10.0.0.1:22')
  })
})

describe('parseSshHistory', () => {
  it('returns an empty list for null, malformed JSON or non-arrays', () => {
    expect(parseSshHistory(null)).toEqual([])
    expect(parseSshHistory('{bad')).toEqual([])
    expect(parseSshHistory('{}')).toEqual([])
  })

  it('drops incomplete records and caps at 1000 entries', () => {
    const invalid = { id: 'x', targetKey: 'k' }
    expect(parseSshHistory(JSON.stringify([record(), invalid]))).toEqual([record()])
    const many = Array.from({ length: 1005 }, (_, i) => record({ id: String(i) }))
    expect(parseSshHistory(JSON.stringify(many))).toHaveLength(1000)
  })
})

describe('loadSshHistory / saveSshHistory', () => {
  it('round-trips records through localStorage with the 1000-entry cap', () => {
    expect(loadSshHistory()).toEqual([])
    const many = Array.from({ length: 1002 }, (_, i) => record({ id: String(i) }))
    saveSshHistory(many)
    expect(loadSshHistory()).toHaveLength(1000)
  })

  it('tolerates unavailable storage', () => {
    vi.stubGlobal('localStorage', {
      getItem: () => { throw new Error('storage unavailable') },
      setItem: () => { throw new Error('quota exceeded') },
    })
    expect(loadSshHistory()).toEqual([])
    expect(() => saveSshHistory([record()])).not.toThrow()
  })
})

describe('appendSshCommand', () => {
  it('trims commands, skips empty ones and deduplicates consecutive identical commands', () => {
    const existing = [record()]
    expect(appendSshCommand(existing, sshTarget('10.0.0.1', 22, 'root'), 'SHA256:AAA', '   ')).toBe(existing)
    expect(appendSshCommand(existing, sshTarget('10.0.0.1', 22, 'root'), 'SHA256:AAA', ' ls -la ')).toBe(existing)
    const next = appendSshCommand(existing, sshTarget('10.0.0.1', 22, 'root'), 'SHA256:AAA', ' pwd ')
    expect(next).toHaveLength(2)
    expect(next[0].command).toBe('pwd')
    expect(next[0].targetKey).toBe(existing[0].targetKey)
    expect(next[0].targetLabel).toBe(existing[0].targetLabel)
    expect(next[0].hostFingerprint).toBe('SHA256:AAA')
    expect(next[1]).toEqual(existing[0])
  })

  it('caps appended history at 1000 records', () => {
    const many = Array.from({ length: 1000 }, (_, i) => record({ id: String(i), command: `cmd-${i}` }))
    const next = appendSshCommand(many, sshTarget('10.0.0.1', 22, 'root'), 'SHA256:AAA', 'newest')
    expect(next).toHaveLength(1000)
    expect(next[0].command).toBe('newest')
    expect(next.at(-1)?.command).toBe('cmd-998')
  })
})

describe('delete helpers', () => {
  const records = [record({ id: '1' }), record({ id: '2' }), record({ id: '3', targetKey: 'other' })]

  it('deletes records by id set', () => {
    expect(deleteSshHistory(records, new Set(['1', '3'])).map((r) => r.id)).toEqual(['2'])
  })

  it('deletes all records for a target', () => {
    expect(deleteSshTargetHistory(records, records[0].targetKey).map((r) => r.id)).toEqual(['3'])
  })
})
