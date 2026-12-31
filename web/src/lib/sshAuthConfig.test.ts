import { describe, expect, it } from 'vitest'
import { buildSshAuthConfig, normalizeSshAuthMethod, type SshAuthFields } from './sshAuthConfig'

const base: SshAuthFields = {
  authMethod: 'password',
  password: 'secret',
  privateKey: '-----BEGIN OPENSSH PRIVATE KEY-----\nKEY\n-----END OPENSSH PRIVATE KEY-----',
  privateKeyPassphrase: 'pass',
}

describe('buildSshAuthConfig', () => {
  it('builds password config without leaking private key fields', () => {
    expect(buildSshAuthConfig(base)).toEqual({ authMethod: 'password', password: 'secret' })
  })

  it('builds private key config without password', () => {
    expect(buildSshAuthConfig({ ...base, authMethod: 'privateKey' })).toEqual({
      authMethod: 'privateKey',
      privateKey: base.privateKey,
      privateKeyPassphrase: 'pass',
    })
  })

  it('builds agent config only', () => {
    expect(buildSshAuthConfig({ ...base, authMethod: 'agent' })).toEqual({ authMethod: 'agent' })
  })

  it('validates required credentials per method', () => {
    expect(() => buildSshAuthConfig({ ...base, password: '' })).toThrow('SSH password is required')
    expect(() => buildSshAuthConfig({ ...base, authMethod: 'privateKey', privateKey: '   ' })).toThrow('SSH private key is required')
  })
})

describe('normalizeSshAuthMethod', () => {
  it('falls back to password for unknown or legacy values', () => {
    expect(normalizeSshAuthMethod('privateKey')).toBe('privateKey')
    expect(normalizeSshAuthMethod('agent')).toBe('agent')
    expect(normalizeSshAuthMethod('')).toBe('password')
    expect(normalizeSshAuthMethod(undefined)).toBe('password')
    expect(normalizeSshAuthMethod('unknown')).toBe('password')
  })
})
