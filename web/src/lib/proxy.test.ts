import { describe, expect, it } from 'vitest'
import { PROXY_TYPES, proxyEnabled, toProxyPayload, type ProxyFormState } from './proxy'

function form(overrides: Partial<ProxyFormState> = {}): ProxyFormState {
  return {
    enabled: true,
    type: 'socks5h',
    host: ' 127.0.0.1 ',
    port: '1080',
    username: 'user',
    password: 'pass',
    ...overrides,
  }
}

describe('proxy', () => {
  it('exposes the backend-supported proxy types', () => {
    expect(PROXY_TYPES).toEqual(['socks5h', 'socks5', 'http', 'https'])
  })

  it('returns undefined when disabled even if fields are filled', () => {
    const state = form({ enabled: false })
    expect(proxyEnabled(state)).toBe(false)
    expect(toProxyPayload(state)).toBeUndefined()
  })

  it('trims host, converts port to a number and preserves credentials', () => {
    expect(toProxyPayload(form({ type: 'http', port: '8080' }))).toEqual({
      type: 'http',
      host: '127.0.0.1',
      port: 8080,
      username: 'user',
      password: 'pass',
    })
  })

  it('falls back to socks5h and port 1080 for empty or invalid values', () => {
    expect(toProxyPayload(form({ type: '', port: 'not-a-number' }))).toEqual({
      type: 'socks5h',
      host: '127.0.0.1',
      port: 1080,
      username: 'user',
      password: 'pass',
    })
  })

  it('keeps enabled configs with an empty host so the backend reports the error', () => {
    expect(toProxyPayload(form({ host: '   ' }))).toEqual({
      type: 'socks5h',
      host: '',
      port: 1080,
      username: 'user',
      password: 'pass',
    })
  })
})
