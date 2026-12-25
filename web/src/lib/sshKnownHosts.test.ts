// SSH 主机密钥信任库的解析与按目标持久化单测。
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  findKnownFingerprint,
  knownHostKey,
  loadKnownHosts,
  parseHostKeyChallenge,
  rememberHostKey,
} from './sshKnownHosts'

const FP_A = 'SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA'
const FP_B = 'SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB'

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
  it('解析首次连接错误中的真实指纹', () => {
    expect(parseHostKeyChallenge(`首次连接请核对并填写 SSH 主机指纹：${FP_A}`))
      .toEqual({ kind: 'first', actual: FP_A })
  })

  it('解析指纹不匹配错误中的真实指纹', () => {
    expect(parseHostKeyChallenge(`SSH 主机指纹不匹配；当前指纹：${FP_B}`))
      .toEqual({ kind: 'mismatch', actual: FP_B })
  })

  it('非主机密钥错误返回 null', () => {
    expect(parseHostKeyChallenge('ssh: handshake failed: EOF')).toBeNull()
    expect(parseHostKeyChallenge('首次连接请核对并填写 SSH 主机指纹：无指纹')).toBeNull()
  })
})

describe('known hosts storage', () => {
  it('按规范化 host:port 隔离记录', () => {
    expect(knownHostKey('Example.COM.', 22)).toBe('example.com:22')
    expect(knownHostKey('[::1]', 2222)).toBe('::1:2222')
    rememberHostKey('Example.COM.', 22, FP_A)
    expect(findKnownFingerprint('example.com', 22)).toBe(FP_A)
    expect(findKnownFingerprint('example.com', 2222)).toBeNull()
    expect(findKnownFingerprint('other.example.com', 22)).toBeNull()
  })

  it('显式确认后更新同一目标的指纹', () => {
    rememberHostKey('10.0.0.1', 22, FP_A)
    rememberHostKey('10.0.0.1', 22, FP_B)
    expect(findKnownFingerprint('10.0.0.1', 22)).toBe(FP_B)
    expect(loadKnownHosts()).toEqual({ '10.0.0.1:22': FP_B })
  })

  it('存储损坏或字段非法时回退为空信任库', () => {
    localStorage.setItem('webutils.ssh.knownHosts', 'not-json')
    expect(loadKnownHosts()).toEqual({})
    localStorage.setItem('webutils.ssh.knownHosts', JSON.stringify({ version: 1, keys: { 'h:22': 'bad' } }))
    expect(loadKnownHosts()).toEqual({})
    expect(findKnownFingerprint('h', 22)).toBeNull()
  })
})
