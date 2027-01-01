import { describe, expect, it } from 'vitest'
import { parseHeaderLines, parseSingleHeaderLines } from './headerLines'

describe('parseHeaderLines', () => {
  it('parses single headers and trims whitespace', () => {
    expect(parseHeaderLines('Authorization: Bearer t\nX-Trace :  1  \n\n')).toEqual({
      Authorization: ['Bearer t'],
      'X-Trace': ['1'],
    })
  })

  it('groups duplicate names case-insensitively while keeping the first spelling', () => {
    expect(parseHeaderLines('Cookie: a=1\ncookie: b=2\nAccept: */*')).toEqual({
      Cookie: ['a=1', 'b=2'],
      Accept: ['*/*'],
    })
  })

  it('ignores malformed lines without a name', () => {
    expect(parseHeaderLines('no-colon\n: empty-name\nX-A: 1')).toEqual({ 'X-A': ['1'] })
  })
})

describe('parseSingleHeaderLines', () => {
  it('joins duplicate values with a comma for single-value consumers', () => {
    expect(parseSingleHeaderLines('X-A: 1\nx-a: 2\nX-B: 3')).toEqual({ 'X-A': '1, 2', 'X-B': '3' })
  })
})
