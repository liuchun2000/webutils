import { normalizeBase64 } from './base64'

export interface WsTextSend {
  message: string
}

export interface WsBinarySend {
  binary: true
  base64: string
}

export type WsSendPayload = WsTextSend | WsBinarySend

export type WsSendResult =
  | { ok: true; payload: WsSendPayload }
  | { ok: false; error: string }

// 构造 WS session.send 的 data：文本模式直接透传输入，二进制模式去掉空白后校验 Base64。
export function buildWsSendPayload(input: string, binary: boolean): WsSendResult {
  if (!binary) return { ok: true, payload: { message: input } }
  const normalized = normalizeBase64(input)
  if (normalized === null) {
    return { ok: false, error: 'binary content must be valid Base64 text' }
  }
  return { ok: true, payload: { binary: true, base64: normalized } }
}
