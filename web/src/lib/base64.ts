// 二进制 / Base64 公共辅助：WS、UDP、MQTT 的二进制输入与 HTTP 响应解码共用同一套校验口径。
// 只接受标准 Base64（含填充），与后端 Go 的 base64.StdEncoding 一致。

export const BASE64_PATTERN = /^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$/

// normalizeBase64 去掉空白并校验；非法内容返回 null。
export function normalizeBase64(input: string): string | null {
  const normalized = input.replace(/\s+/g, '')
  return BASE64_PATTERN.test(normalized) ? normalized : null
}

export function bytesToBase64(bytes: Uint8Array): string {
  // 分块拼接避免 String.fromCharCode 参数过多导致栈溢出。
  let binary = ''
  const chunk = 0x8000
  for (let i = 0; i < bytes.length; i += chunk) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunk))
  }
  return btoa(binary)
}

export function base64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64)
  const out = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
  return out
}
