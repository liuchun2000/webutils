// @vitest-environment happy-dom
import { describe, expect, it, vi } from 'vitest'
import type { HttpResponseData } from './eventReducer'
import {
  base64ToBytes,
  bytesEqual,
  concatChunks,
  downloadResponseBody,
  downloadStreamingBody,
  formatByteSize,
  formatResponseBody,
  hexDump,
  isBinaryContentType,
  isJsonBody,
  responseBodyBytes,
  responseSizeBytes,
  suggestExportName,
} from './httpResponse'

const PNG_BYTES = new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0xff, 0xfe])
const PNG_BASE64 = 'iVBORw0KGgoA//4='

function response(overrides: Partial<HttpResponseData> = {}): HttpResponseData {
  return {
    status: 200, statusText: '200 OK', headers: {}, body: '', durationMs: 1, ...overrides,
  }
}

describe('responseBodyBytes', () => {
  it('decodes base64 for binary responses and keeps raw bytes intact', () => {
    const resp = response({ binary: true, bodyBase64: PNG_BASE64 })
    expect(Array.from(responseBodyBytes(resp))).toEqual(Array.from(PNG_BYTES))
  })

  it('encodes UTF-8 text responses', () => {
    const bytes = responseBodyBytes(response({ body: '中' }))
    expect(Array.from(bytes)).toEqual([0xe4, 0xb8, 0xad])
  })

  it('rejects malformed base64 instead of silently returning an empty body', () => {
    expect(() => base64ToBytes('not base64!')).toThrow()
  })
})

describe('responseSizeBytes', () => {
  it('prefers the backend size and falls back to decoded byte length', () => {
    expect(responseSizeBytes(response({ binary: true, bodyBase64: PNG_BASE64, sizeBytes: 99 }))).toBe(99)
    expect(responseSizeBytes(response({ binary: true, bodyBase64: PNG_BASE64 }))).toBe(PNG_BYTES.length)
    expect(responseSizeBytes(response({ body: '中' }))).toBe(3)
  })
})

describe('bytesEqual', () => {
  it('compares byte content and length', () => {
    expect(bytesEqual(new Uint8Array([1, 2]), new Uint8Array([1, 2]))).toBe(true)
    expect(bytesEqual(new Uint8Array([1, 2]), new Uint8Array([1, 3]))).toBe(false)
    expect(bytesEqual(new Uint8Array([1]), new Uint8Array([1, 2]))).toBe(false)
  })
})

describe('formatResponseBody', () => {
  it('pretty prints valid JSON and keeps non-JSON text unchanged', () => {
    expect(formatResponseBody('{"a":1}')).toBe('{\n  "a": 1\n}')
    expect(formatResponseBody('plain text')).toBe('plain text')
  })
})

describe('isJsonBody', () => {
  it('accepts JSON objects and arrays and rejects literals and plain text', () => {
    expect(isJsonBody('{"a":1}')).toBe(true)
    expect(isJsonBody('  [1, 2] ')).toBe(true)
    expect(isJsonBody('123')).toBe(false)
    expect(isJsonBody('"text"')).toBe(false)
    expect(isJsonBody('plain text')).toBe(false)
    expect(isJsonBody('{bad')).toBe(false)
    expect(isJsonBody('')).toBe(false)
  })
})

describe('isBinaryContentType', () => {
  it('matches the backend binary type heuristic', () => {
    expect(isBinaryContentType('application/json; charset=utf-8')).toBe(false)
    expect(isBinaryContentType('text/plain; charset=utf-8')).toBe(false)
    expect(isBinaryContentType('image/svg+xml')).toBe(false)
    expect(isBinaryContentType('image/png')).toBe(true)
    expect(isBinaryContentType('application/octet-stream')).toBe(true)
    expect(isBinaryContentType('')).toBe(false)
  })
})

describe('concatChunks', () => {
  it('joins chunk bytes in order', () => {
    const merged = concatChunks([new Uint8Array([1, 2]), new Uint8Array([]), new Uint8Array([3])])
    expect(Array.from(merged)).toEqual([1, 2, 3])
    expect(concatChunks([]).length).toBe(0)
  })
})

describe('downloadStreamingBody', () => {
  it('downloads all received bytes with content type and suggested filename', async () => {
    const origCreate = URL.createObjectURL
    const origRevoke = URL.revokeObjectURL
    const createObjectURL = vi.fn<(blob: Blob) => string>(() => 'blob:stream')
    URL.createObjectURL = createObjectURL
    URL.revokeObjectURL = vi.fn()
    const downloaded: string[] = []
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      downloaded.push(this.download)
    })
    try {
      downloadStreamingBody({
        chunks: [new Uint8Array([0x68, 0x69]), new Uint8Array([0x21])],
        headers: { 'content-type': ['text/plain; charset=utf-8'] },
        finalUrl: 'https://example.com/stream/result',
      })
      expect(click).toHaveBeenCalledTimes(1)
      expect(downloaded).toEqual(['result'])
      const blob = createObjectURL.mock.calls[0][0] as Blob
      expect(blob.type).toBe('text/plain; charset=utf-8')
      expect(new TextDecoder().decode(await blob.arrayBuffer())).toBe('hi!')
    } finally {
      URL.createObjectURL = origCreate
      URL.revokeObjectURL = origRevoke
      click.mockRestore()
    }
  })
})

describe('formatByteSize', () => {
  it('formats bytes, kilobytes and megabytes', () => {
    expect(formatByteSize(0)).toBe('0 B')
    expect(formatByteSize(-1)).toBe('0 B')
    expect(formatByteSize(512)).toBe('512 B')
    expect(formatByteSize(1024)).toBe('1.0 KB')
    expect(formatByteSize(1536)).toBe('1.5 KB')
    expect(formatByteSize(4 * 1024 * 1024)).toBe('4.00 MB')
  })
})

describe('hexDump', () => {
  it('renders 16 bytes per line with offset and ascii column', () => {
    const bytes = new Uint8Array(17)
    bytes.set(PNG_BYTES)
    bytes[11] = 0x41
    const { text, truncated } = hexDump(bytes)
    const lines = text.split('\n')
    expect(truncated).toBe(false)
    expect(lines).toHaveLength(2)
    expect(lines[0]).toBe('00000000  89 50 4e 47 0d 0a 1a 0a  00 ff fe 41 00 00 00 00  |.PNG.......A....|')
    expect(lines[1].startsWith('00000010  00')).toBe(true)
  })

  it('caps the preview at maxBytes and reports truncation', () => {
    const { text, truncated } = hexDump(PNG_BYTES, 4)
    expect(truncated).toBe(true)
    expect(text.split('\n')).toHaveLength(1)
    expect(text).toContain('89 50 4e 47')
    expect(text).not.toContain('0d')
    expect(text.endsWith('|.PNG|')).toBe(true)
  })

  it('returns empty text for an empty body', () => {
    expect(hexDump(new Uint8Array())).toEqual({ text: '', truncated: false })
  })
})

describe('suggestExportName', () => {
  it('prefers the Content-Disposition filename', () => {
    expect(suggestExportName('https://example.com/a', { 'Content-Disposition': ['attachment; filename="report.bin"'] }, true))
      .toBe('report.bin')
  })

  it('decodes RFC 5987 filename* values', () => {
    const headers = { 'content-disposition': [`attachment; filename*=UTF-8''%E6%8A%A5%E5%91%8A.txt`] }
    expect(suggestExportName(undefined, headers, false)).toBe('报告.txt')
  })

  it('strips path separators and control characters from filenames', () => {
    expect(suggestExportName(undefined, { 'Content-Disposition': ['attachment; filename="../e:vil\\name.txt"'] }, false))
      .toBe('.._e_vil_name.txt')
  })

  it('falls back to the last decoded URL segment', () => {
    expect(suggestExportName('https://example.com/files/%E6%B5%8B%E8%AF%95.json?x=1', undefined, false))
      .toBe('测试.json')
  })

  it('falls back to default names when URL and header are unusable', () => {
    expect(suggestExportName('https://example.com/', undefined, true)).toBe('response.bin')
    expect(suggestExportName(undefined, undefined, false)).toBe('response.txt')
    expect(suggestExportName('not a url', undefined, true)).toBe('response.bin')
  })
})

describe('downloadResponseBody', () => {
  it('downloads binary responses with original bytes, mime type and filename', async () => {
    const origCreate = URL.createObjectURL
    const origRevoke = URL.revokeObjectURL
    const createObjectURL = vi.fn<(blob: Blob) => string>(() => 'blob:test')
    const revokeObjectURL = vi.fn()
    URL.createObjectURL = createObjectURL
    URL.revokeObjectURL = revokeObjectURL
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    try {
      const resp = response({
        binary: true,
        bodyBase64: PNG_BASE64,
        finalUrl: 'https://example.com/download/image',
        headers: {
          'Content-Type': ['image/png'],
          'Content-Disposition': ['attachment; filename="image.png"'],
        },
      })
      downloadResponseBody(resp)

      expect(click).toHaveBeenCalledTimes(1)
      expect(createObjectURL).toHaveBeenCalledTimes(1)
      const blob = createObjectURL.mock.calls[0][0] as Blob
      expect(blob.type).toBe('image/png')
      expect(Array.from(new Uint8Array(await blob.arrayBuffer()))).toEqual(Array.from(PNG_BYTES))

      expect(document.querySelectorAll('a')).toHaveLength(0)
      await new Promise((resolve) => setTimeout(resolve, 0))
      expect(revokeObjectURL).toHaveBeenCalledWith('blob:test')
    } finally {
      URL.createObjectURL = origCreate
      URL.revokeObjectURL = origRevoke
      click.mockRestore()
    }
  })
})
