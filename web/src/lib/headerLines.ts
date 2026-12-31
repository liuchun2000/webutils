// 解析面板中的 "key: value" 行文本。HTTP 请求头保留同名头的全部取值，
// 供后端按重复头原样发送；WS 等只接受单值的场景用 parseSingleHeaderLines 合并。
export function parseHeaderLines(text: string): Record<string, string[]> {
  const groups = new Map<string, { key: string; values: string[] }>()
  for (const rawLine of text.split(/\r?\n/)) {
    const line = rawLine.trim()
    if (!line) continue
    const idx = line.indexOf(':')
    if (idx <= 0) continue
    const name = line.slice(0, idx).trim()
    const value = line.slice(idx + 1).trim()
    if (!name) continue
    const lower = name.toLowerCase()
    const existing = groups.get(lower)
    if (existing) existing.values.push(value)
    else groups.set(lower, { key: name, values: [value] })
  }
  const out: Record<string, string[]> = {}
  for (const { key, values } of groups.values()) out[key] = values
  return out
}

// 同名头按 HTTP 规范可合并语义（", " 连接）压成单值。
export function parseSingleHeaderLines(text: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const [key, values] of Object.entries(parseHeaderLines(text))) {
    out[key] = values.join(', ')
  }
  return out
}
