// HTTP 响应体的字节还原、Hex 预览与导出辅助。
// 文本响应以 UTF-8 文本传输；二进制响应由后端以 Base64 传输。这里统一还原成
// 字节数组，Hex 预览与导出都基于同一份字节，保证导出内容与收到的原始数据一致。
import type { HttpResponseData } from './eventReducer'

export type BodyViewMode = 'text' | 'hex'

// Hex 预览最多渲染的字节数：避免把数 MB 的二进制展开成超大 DOM 文本，
// 完整内容通过导出获取。
export const HEX_PREVIEW_BYTES = 16 * 1024

export function base64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64)
  const out = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
  return out
}

export function responseBodyBytes(resp: Pick<HttpResponseData, 'body' | 'bodyBase64' | 'binary'>): Uint8Array {
  if (resp.binary && resp.bodyBase64) return base64ToBytes(resp.bodyBase64)
  return new TextEncoder().encode(resp.body ?? '')
}

export function responseSizeBytes(
  resp: Pick<HttpResponseData, 'body' | 'bodyBase64' | 'binary' | 'sizeBytes'>,
): number {
  if (typeof resp.sizeBytes === 'number') return resp.sizeBytes
  return responseBodyBytes(resp).length
}

export function bytesEqual(a: Uint8Array, b: Uint8Array): boolean {
  if (a.length !== b.length) return false
  for (let i = 0; i < a.length; i++) {
    if (a[i] !== b[i]) return false
  }
  return true
}

// formatResponseBody 对 JSON 文本做缩进展示，非 JSON 原样返回。
export function formatResponseBody(body: string): string {
  try {
    return JSON.stringify(JSON.parse(body), null, 2)
  } catch {
    return body
  }
}

export function formatByteSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

// hexDump 生成 16 字节一行的经典十六进制预览；超过 maxBytes 的部分不渲染。
export function hexDump(bytes: Uint8Array, maxBytes = HEX_PREVIEW_BYTES): { text: string; truncated: boolean } {
  const limit = Math.min(bytes.length, Math.max(0, maxBytes))
  const truncated = bytes.length > limit
  const lines: string[] = []
  for (let offset = 0; offset < limit; offset += 16) {
    const chunk = bytes.subarray(offset, Math.min(offset + 16, limit))
    const hex: string[] = []
    let ascii = ''
    for (let i = 0; i < 16; i++) {
      if (i < chunk.length) {
        const b = chunk[i]
        hex.push(b.toString(16).padStart(2, '0'))
        ascii += b >= 0x20 && b <= 0x7e ? String.fromCharCode(b) : '.'
      } else {
        hex.push('  ')
      }
    }
    const hexText = `${hex.slice(0, 8).join(' ')}  ${hex.slice(8).join(' ')}`
    lines.push(`${offset.toString(16).padStart(8, '0')}  ${hexText}  |${ascii}|`)
  }
  return { text: lines.join('\n'), truncated }
}

function headerValue(headers: Record<string, string[]> | undefined, name: string): string {
  if (!headers) return ''
  const target = name.toLowerCase()
  for (const [k, values] of Object.entries(headers)) {
    if (k.toLowerCase() === target && values.length > 0) return values[0]
  }
  return ''
}

// filenameFromDisposition 提取 Content-Disposition 中的文件名，优先 RFC 5987 的 filename*。
function filenameFromDisposition(header: string): string {
  const star = /filename\*\s*=\s*([^;]+)/i.exec(header)
  if (star?.[1]) {
    const value = star[1].trim().replace(/^"|"$/g, '')
    const quote = value.indexOf("''")
    const encoded = quote >= 0 ? value.slice(quote + 2) : value
    try {
      return decodeURIComponent(encoded)
    } catch {
      /* 非法转义时回退到 filename 或 URL 推导 */
    }
  }
  const plain = /filename\s*=\s*("([^"]*)"|[^;]+)/i.exec(header)
  if (plain) return (plain[2] ?? plain[1]).trim()
  return ''
}

// sanitizeFilename 去掉路径分隔符、控制字符等不适合作为下载文件名的字符。
function sanitizeFilename(name: string): string {
  const cleaned = name.replace(/[\\/:*?"<>|\u0000-\u001f\u007f]/g, '_').trim()
  if (!cleaned || cleaned === '.' || cleaned === '..') return ''
  return cleaned.slice(0, 120)
}

// suggestExportName 按 Content-Disposition → URL 路径末段 → 默认名的顺序推导导出文件名。
export function suggestExportName(
  finalUrl: string | undefined,
  headers: Record<string, string[]> | undefined,
  binary: boolean | undefined,
): string {
  const disposition = headerValue(headers, 'content-disposition')
  if (disposition) {
    const fromHeader = sanitizeFilename(filenameFromDisposition(disposition))
    if (fromHeader) return fromHeader
  }
  if (finalUrl) {
    try {
      const segment = new URL(finalUrl).pathname.split('/').filter(Boolean).pop() ?? ''
      const fromUrl = sanitizeFilename(decodeURIComponent(segment))
      if (fromUrl) return fromUrl
    } catch {
      /* 非法 URL 或转义时使用默认名 */
    }
  }
  return binary ? 'response.bin' : 'response.txt'
}

// downloadResponseBody 把响应体按原始字节导出为文件。
export function downloadResponseBody(resp: HttpResponseData): void {
  const bytes = responseBodyBytes(resp)
  const contentType = headerValue(resp.headers, 'content-type')
    || (resp.binary ? 'application/octet-stream' : 'text/plain;charset=utf-8')
  const blob = new Blob([bytes.buffer as ArrayBuffer], { type: contentType })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = suggestExportName(resp.finalUrl, resp.headers, resp.binary)
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 0)
}
