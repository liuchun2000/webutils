import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { clearSavedCredentials, SAVED_CREDENTIAL_KEYS } from './credentialStorage'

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

describe('clearSavedCredentials', () => {
  it('removes only saved password keys and preserves other settings', () => {
    localStorage.setItem('webutils.settings.ssh.password', JSON.stringify('secret'))
    localStorage.setItem('webutils.settings.ssh.savedPasswords', JSON.stringify({ '["10.0.0.1",22,"root"]': 'secret' }))
    localStorage.setItem('webutils.settings.http.proxy.password', JSON.stringify('proxypass'))
    localStorage.setItem('webutils.settings.http.url', JSON.stringify('https://example.com'))
    localStorage.setItem('webutils.ssh.knownHosts', JSON.stringify({}))

    expect(clearSavedCredentials()).toBe(3)
    for (const key of SAVED_CREDENTIAL_KEYS) {
      expect(localStorage.getItem(key)).toBeNull()
    }
    expect(localStorage.getItem('webutils.settings.http.url')).toBe(JSON.stringify('https://example.com'))
    expect(localStorage.getItem('webutils.ssh.knownHosts')).toBe(JSON.stringify({}))
    expect(clearSavedCredentials()).toBe(0)
  })
})
