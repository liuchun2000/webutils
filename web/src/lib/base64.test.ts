import { describe, expect, it } from 'vitest'
import { base64ToBytes, bytesToBase64, normalizeBase64 } from './base64'

describe('base64 helpers', () => {
  it('normalizes whitespace and rejects non-standard input', () => {
    expect(normalizeBase64(' AP/+\n ')).toBe('AP/+')
    expect(normalizeBase64('')).toBe('')
    for (const bad of ['!!!', 'A', 'AB=A', 'AAEC/w=']) {
      expect(normalizeBase64(bad)).toBeNull()
    }
  })

  it('round-trips arbitrary bytes including NUL and invalid UTF-8', () => {
    const bytes = new Uint8Array([0x00, 0xff, 0xfe, 0x41])
    expect(bytesToBase64(bytes)).toBe('AP/+QQ==')
    expect(Array.from(base64ToBytes('AP/+QQ=='))).toEqual(Array.from(bytes))
  })
})
