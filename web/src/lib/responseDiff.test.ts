import { describe, expect, it } from 'vitest'
import type { HttpResponseData } from './eventReducer'
import { compareResponseBodies, diffHeaders, diffLines } from './responseDiff'

function response(overrides: Partial<HttpResponseData> = {}): HttpResponseData {
  return { status: 200, statusText: 'OK', headers: {}, body: '', durationMs: 1, ...overrides }
}

describe('diffLines', () => {
  it('returns equal for identical text', () => {
    expect(diffLines('a\nb', 'a\nb')).toEqual({ kind: 'equal' })
  })

  it('marks unchanged, removed and added lines', () => {
    const result = diffLines('a\nb\nc', 'a\nB\nc\nd')
    expect(result.kind).toBe('diff')
    if (result.kind !== 'diff') return
    expect(result.truncated).toBe(false)
    expect(result.lines).toEqual([
      { type: 'same', text: 'a' },
      { type: 'remove', text: 'b' },
      { type: 'add', text: 'B' },
      { type: 'same', text: 'c' },
      { type: 'add', text: 'd' },
    ])
  })

  it('caps output at maxLines and reports truncation', () => {
    const base = Array.from({ length: 10 }, (_, i) => `old-${i}`).join('\n')
    const current = Array.from({ length: 10 }, (_, i) => `new-${i}`).join('\n')
    const result = diffLines(base, current, 3)
    expect(result.kind).toBe('diff')
    if (result.kind !== 'diff') return
    expect(result.lines).toHaveLength(3)
    expect(result.truncated).toBe(true)
  })

  it('skips very large inputs instead of building a giant DP table', () => {
    const lines = (prefix: string) => Array.from({ length: 1100 }, (_, i) => `${prefix}-${i}`).join('\n')
    expect(diffLines(lines('a'), lines('b'))).toEqual({ kind: 'tooLarge' })
  })
})

describe('diffHeaders', () => {
  it('returns no diffs for equal headers regardless of case', () => {
    expect(diffHeaders(
      { 'Content-Type': ['text/html'], 'X-A': ['1'] },
      { 'content-type': ['text/html'], 'x-a': ['1'] },
    )).toEqual([])
  })

  it('reports changed, removed and added headers including multi-value changes', () => {
    const diffs = diffHeaders(
      { 'Set-Cookie': ['a=1'], 'X-Same': ['1'], 'X-Gone': ['old'] },
      { 'Set-Cookie': ['a=1', 'b=2'], 'X-Same': ['1'], 'X-New': ['new'] },
    )
    expect(diffs).toEqual([
      { name: 'Set-Cookie', base: ['a=1'], current: ['a=1', 'b=2'] },
      { name: 'X-Gone', base: ['old'], current: [] },
      { name: 'X-New', base: [], current: ['new'] },
    ])
  })
})

describe('compareResponseBodies', () => {
  it('compares binary responses by raw bytes', () => {
    expect(compareResponseBodies(
      response({ binary: true, bodyBase64: 'AAEC' }),
      response({ binary: true, bodyBase64: 'AAEC' }),
    )).toEqual({ kind: 'binary', equal: true })
    expect(compareResponseBodies(
      response({ binary: true, bodyBase64: 'AAEC' }),
      response({ binary: true, bodyBase64: 'AAED' }),
    )).toEqual({ kind: 'binary', equal: false })
  })

  it('pretty prints JSON before diffing text bodies', () => {
    const result = compareResponseBodies(response({ body: '{"a":1}' }), response({ body: '{"a":2}' }))
    expect(result.kind).toBe('text')
    if (result.kind !== 'text' || result.diff.kind !== 'diff') return
    expect(result.diff.lines).toEqual([
      { type: 'same', text: '{' },
      { type: 'remove', text: '  "a": 1' },
      { type: 'add', text: '  "a": 2' },
      { type: 'same', text: '}' },
    ])
  })

  it('detects identical text bodies without diffing', () => {
    expect(compareResponseBodies(response({ body: 'same' }), response({ body: 'same' })))
      .toEqual({ kind: 'text', diff: { kind: 'equal' } })
  })
})
