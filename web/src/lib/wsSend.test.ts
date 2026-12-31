import { describe, expect, it } from 'vitest'
import { buildWsSendPayload } from './wsSend'

describe('buildWsSendPayload', () => {
  it('passes text input through without binary fields', () => {
    expect(buildWsSendPayload('hello', false)).toEqual({ ok: true, payload: { message: 'hello' } })
    expect(buildWsSendPayload('AAEC/w==', false)).toEqual({ ok: true, payload: { message: 'AAEC/w==' } })
  })

  it('wraps valid base64 and strips whitespace', () => {
    expect(buildWsSendPayload('AAEC/w==', true)).toEqual({
      ok: true, payload: { binary: true, base64: 'AAEC/w==' },
    })
    expect(buildWsSendPayload(' AAEC\n /w== ', true)).toEqual({
      ok: true, payload: { binary: true, base64: 'AAEC/w==' },
    })
    expect(buildWsSendPayload('', true)).toEqual({ ok: true, payload: { binary: true, base64: '' } })
  })

  it('rejects invalid base64', () => {
    for (const bad of ['!!!', 'AAE', 'A===', 'AB=A', 'AAEC/w=']) {
      expect(buildWsSendPayload(bad, true)).toEqual({ ok: false, error: 'binary content must be valid Base64 text' })
    }
  })
})
