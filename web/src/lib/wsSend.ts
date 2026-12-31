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

// 标准 Base64（含填充），与后端 base64.StdEncoding.DecodeString 的接受范围一致。
const BASE64_PATTERN = /^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$/

// 构造 WS session.send 的 data：文本模式直接透传输入，二进制模式去掉空白后校验 Base64。
export function buildWsSendPayload(input: string, binary: boolean): WsSendResult {
  if (!binary) return { ok: true, payload: { message: input } }
  const normalized = input.replace(/\s+/g, '')
  if (!BASE64_PATTERN.test(normalized)) {
    return { ok: false, error: 'binary content must be valid Base64 text' }
  }
  return { ok: true, payload: { binary: true, base64: normalized } }
}
