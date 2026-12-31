// HTTP multipart/form-data 表单字段构造与文件转 Base64 辅助。
import { bytesToBase64 } from './base64'

export interface MultipartFieldRow {
  name: string
  value: string
  isFile: boolean
  fileName: string
  contentType: string
  base64: string
}

export interface MultipartFieldPayload {
  name: string
  value?: string
  fileName?: string
  contentType?: string
  base64?: string
}

export type MultipartBuildResult =
  | { ok: true; fields: MultipartFieldPayload[] }
  | { ok: false; error: string }

// buildMultipartFields 把表单行转换为发给后端的 multipart 字段数组。
// 完全空白的文本行忽略；有内容但没有字段名报错；文件行必须已选择文件，
// 内容始终以 base64 提交，避免非 UTF-8 字节在 JSON 中损坏。
export function buildMultipartFields(rows: MultipartFieldRow[]): MultipartBuildResult {
  const fields: MultipartFieldPayload[] = []
  for (let i = 0; i < rows.length; i++) {
    const row = rows[i]
    const name = row.name.trim()
    const hasContent = row.isFile || row.value !== ''
    if (!name && !hasContent) continue
    if (!name) return { ok: false, error: `multipart field ${i + 1}: name is required` }
    if (row.isFile) {
      if (row.fileName === '') return { ok: false, error: `multipart field ${i + 1}: no file selected` }
      const field: MultipartFieldPayload = { name, fileName: row.fileName, base64: row.base64 }
      if (row.contentType.trim()) field.contentType = row.contentType.trim()
      fields.push(field)
    } else {
      fields.push({ name, value: row.value })
    }
  }
  if (fields.length === 0) return { ok: false, error: 'multipart form has no fields' }
  return { ok: true, fields }
}

export async function fileToBase64(file: File): Promise<string> {
  return bytesToBase64(new Uint8Array(await file.arrayBuffer()))
}
