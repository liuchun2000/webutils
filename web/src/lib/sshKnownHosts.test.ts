// SSH 主机密钥错误解析与旧浏览器信任库迁移单测。
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  knownHostKey,
  loadLegacyKnownHosts,
  parseHostKeyChallenge,
  takeLegacyKnownHost,
} from './sshKnownHosts'

const FP_A = 'SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA'
const FP_B = 'SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB'
const LEGACY_KEY = 'webutils.ssh.knownHosts'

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

describe('parseHostKeyChallenge', () => {
  it('解析信任库指纹变更错误中的旧/新指纹', () => {
    expect(parseHostKeyChallenge(`SSH host key changed; previously trusted: ${FP_A}; current fingerprint: ${FP_B}`))
      .toEqual({ kind: 'changed', expected: FP_A, actual: FP_B })
  })

  it('解析显式指纹不匹配错误中的真实指纹', () => {
    expect(parseHostKeyChallenge(`SSH host key mismatch; current fingerprint: ${FP_B}`))
      .toEqual({ kind: 'mismatch', actual: FP_B })
  })

  it('非主机密钥错误返回 null', () => {
    expect(parseHostKeyChallenge('ssh: handshake failed: EOF')).toBeNull()
    expect(parseHostKeyChallenge('SSH host key mismatch; current fingerprint: none')).toBeNull()
  })
})

describe('known host key normalization', () => {
  it('与后端使用一致的规范化 host:port 键', () => {
    expect(knownHostKey('Example.COM.', 22)).toBe('example.com:22')
    expect(knownHostKey('  EXAMPLE.com  ', 2222)).toBe('example.com:2222')
    expect(knownHostKey('[2001:DB8::1]', 22)).toBe('[2001:db8::1]:22')
    expect(knownHostKey('2001:db8::1', 2200)).toBe('[2001:db8::1]:2200')
  })
})

describe('legacy localStorage migration', () => {
  it('按目标取出并移除旧记录，保留其他目标', () => {
    localStorage.setItem(LEGACY_KEY, JSON.stringify({
      version: 1,
      keys: { 'example.com:22': FP_A, '10.0.0.1:22': FP_B },
    }))
    expect(takeLegacyKnownHost('Example.COM.', 22)).toBe(FP_A)
    expect(loadLegacyKnownHosts()).toEqual({ '10.0.0.1:22': FP_B })
    expect(takeLegacyKnownHost('example.com', 2222)).toBeNull()
  })

  it('移除最后一条旧记录后删除存储键', () => {
    localStorage.setItem(LEGACY_KEY, JSON.stringify({ version: 1, keys: { 'h:22': FP_A } }))
    expect(takeLegacyKnownHost('h', 22)).toBe(FP_A)
    expect(localStorage.getItem(LEGACY_KEY)).toBeNull()
  })

  it('存储损坏或指纹非法时回退为空表', () => {
    localStorage.setItem(LEGACY_KEY, 'not-json')
    expect(loadLegacyKnownHosts()).toEqual({})
    localStorage.setItem(LEGACY_KEY, JSON.stringify({ version: 1, keys: { 'h:22': 'bad' } }))
    expect(loadLegacyKnownHosts()).toEqual({})
  })
})
