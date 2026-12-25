import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { readSavedValue, reloadSavedValues, writeSavedValue } from './savedSettings'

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

const KEY = 'webutils.settings.http.url'

beforeEach(() => {
  vi.stubGlobal('localStorage', memoryStorage())
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('readSavedValue', () => {
  it('returns the default when missing, malformed or of a different type', () => {
    expect(readSavedValue(KEY, 'default')).toBe('default')
    localStorage.setItem(KEY, '{not json')
    expect(readSavedValue(KEY, 'default')).toBe('default')
    localStorage.setItem(KEY, JSON.stringify(42))
    expect(readSavedValue(KEY, 'default')).toBe('default')
    localStorage.setItem(KEY, JSON.stringify(''))
    expect(readSavedValue(KEY, 'default')).toBe('')
  })

  it('restores values matching the default type', () => {
    localStorage.setItem('webutils.settings.ws.showHeartbeat', JSON.stringify(true))
    expect(readSavedValue('webutils.settings.ws.showHeartbeat', false)).toBe(true)
    localStorage.setItem(KEY, JSON.stringify('https://example.com'))
    expect(readSavedValue(KEY, 'default')).toBe('https://example.com')
  })

  it('falls back to the default when storage throws', () => {
    vi.stubGlobal('localStorage', {
      getItem: () => { throw new Error('storage unavailable') },
    })
    expect(readSavedValue(KEY, 'default')).toBe('default')
  })
})

describe('writeSavedValue', () => {
  it('does not write back the default when the key was cleared', () => {
    writeSavedValue(KEY, 'default', 'default')
    expect(localStorage.getItem(KEY)).toBeNull()
  })

  it('persists non-default values and writes back defaults for existing keys', () => {
    writeSavedValue(KEY, 'https://example.com', 'default')
    expect(localStorage.getItem(KEY)).toBe(JSON.stringify('https://example.com'))
    writeSavedValue(KEY, 'default', 'default')
    expect(localStorage.getItem(KEY)).toBe(JSON.stringify('default'))
  })

  it('ignores storage errors', () => {
    vi.stubGlobal('localStorage', {
      getItem: () => null,
      setItem: () => { throw new Error('quota exceeded') },
    })
    expect(() => writeSavedValue(KEY, 'value', 'default')).not.toThrow()
  })
})

describe('reloadSavedValues', () => {
  it('does not throw when no form is mounted', () => {
    expect(() => reloadSavedValues()).not.toThrow()
  })
})
