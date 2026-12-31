import { describe, expect, it } from 'vitest'
import {
  buildMatchSegments,
  findTextMatches,
  MAX_SEARCH_MATCHES,
} from './httpSearch'

describe('findTextMatches', () => {
  it('returns non-overlapping matches case-insensitively by default', () => {
    const result = findTextMatches('Foo bar foo FOO', 'foo')
    expect(result.indices).toEqual([0, 8, 12])
    expect(result.limited).toBe(false)
  })

  it('respects case sensitivity and finds non-ASCII matches', () => {
    expect(findTextMatches('Foo foo', 'Foo', { caseSensitive: true }).indices).toEqual([0])
    expect(findTextMatches('你好，世界，你好', '你好').indices).toEqual([0, 6])
  })

  it('escapes regexp metacharacters and handles empty input', () => {
    expect(findTextMatches('a+b a+b', 'a+b').indices).toEqual([0, 4])
    expect(findTextMatches('abc', '')).toEqual({ indices: [], limited: false })
    expect(findTextMatches('', 'a')).toEqual({ indices: [], limited: false })
    expect(findTextMatches('abc', 'z')).toEqual({ indices: [], limited: false })
  })

  it('caps matches and reports when more matches exist', () => {
    const text = 'a'.repeat(MAX_SEARCH_MATCHES + 5)
    const result = findTextMatches(text, 'a')
    expect(result.indices).toHaveLength(MAX_SEARCH_MATCHES)
    expect(result.limited).toBe(true)

    const exact = findTextMatches('a'.repeat(MAX_SEARCH_MATCHES), 'a')
    expect(exact.indices).toHaveLength(MAX_SEARCH_MATCHES)
    expect(exact.limited).toBe(false)
  })
})

describe('buildMatchSegments', () => {
  it('splits text into plain and highlighted segments around matches', () => {
    const text = 'one two one'
    const { indices } = findTextMatches(text, 'one')
    expect(buildMatchSegments(text, indices, 3, 1)).toEqual([
      { text: 'one', match: true, active: false },
      { text: ' two ', match: false, active: false },
      { text: 'one', match: true, active: true },
    ])
  })

  it('returns a single plain segment when there is no query or match', () => {
    expect(buildMatchSegments('abc', [], 0, 0)).toEqual([{ text: 'abc', match: false, active: false }])
    expect(buildMatchSegments('', [], 3, 0)).toEqual([])
  })
})
