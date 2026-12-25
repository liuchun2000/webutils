import { describe, expect, it } from 'vitest'
import { sshPasswordKey, updateSavedPasswords } from './sshSavedPasswords'

describe('sshSavedPasswords', () => {
  it('keys passwords by normalized host, port and username', () => {
    const a = sshPasswordKey('Example.COM', 22, 'root')
    expect(a).toBe(sshPasswordKey('example.com.', 22, 'root'))
    expect(a).not.toBe(sshPasswordKey('example.com', 2222, 'root'))
    expect(a).not.toBe(sshPasswordKey('example.com', 22, 'admin'))
  })

  it('stores, updates and forgets passwords per target without mutating other targets', () => {
    const empty = {}
    const first = updateSavedPasswords(empty, '10.0.0.1', 22, 'root', 'secret-a')
    expect(first[sshPasswordKey('10.0.0.1', 22, 'root')]).toBe('secret-a')
    expect(empty).toEqual({})

    const second = updateSavedPasswords(first, '10.0.0.2', 2200, 'admin', 'secret-b')
    expect(second[sshPasswordKey('10.0.0.1', 22, 'root')]).toBe('secret-a')
    expect(second[sshPasswordKey('10.0.0.2', 2200, 'admin')]).toBe('secret-b')

    const updated = updateSavedPasswords(second, '10.0.0.1', 22, 'root', 'new-a')
    expect(updated[sshPasswordKey('10.0.0.1', 22, 'root')]).toBe('new-a')
    expect(updated[sshPasswordKey('10.0.0.2', 2200, 'admin')]).toBe('secret-b')

    const forgotten = updateSavedPasswords(updated, '10.0.0.1', 22, 'root', '')
    expect(forgotten).not.toHaveProperty(sshPasswordKey('10.0.0.1', 22, 'root'))
    expect(forgotten[sshPasswordKey('10.0.0.2', 2200, 'admin')]).toBe('secret-b')
  })

  it('returns the same map when the password is unchanged', () => {
    const map = { [sshPasswordKey('10.0.0.1', 22, 'root')]: 'secret' }
    expect(updateSavedPasswords(map, '10.0.0.1', 22, 'root', 'secret')).toBe(map)
  })
})
