export interface ParsedRequest {
  method: string
  url: string
  headers: string
  body: string
}

export function parseRequestCommand(source: string): ParsedRequest | null {
  const text = source.trim()
  if (/^curl(?:\.exe)?\b/i.test(text)) return parseCurl(text)
  if (/^(?:\$[\w]+\s*=\s*)?(?:&\s*)?(?:Invoke-RestMethod|Invoke-WebRequest|iwr|irm)\b/i.test(text)) return parsePowerShell(text)
  if (/\bfetch\s*\(/.test(text)) return parseFetch(text)
  return null
}

function parseCurl(source: string): ParsedRequest | null {
  const tokens = shellTokens(source.replace(/\\\r?\n/g, ' '))
  let method = ''
  let url = ''
  const headers: string[] = []
  const body: string[] = []
  for (let i = 1; i < tokens.length; i++) {
    const token = tokens[i]
    if (token === '-X' || token === '--request') method = tokens[++i] ?? ''
    else if (token === '-H' || token === '--header') headers.push(tokens[++i] ?? '')
    else if (['-d', '--data', '--data-raw', '--data-binary', '--data-urlencode'].includes(token)) body.push(tokens[++i] ?? '')
    else if (token === '--url') url = tokens[++i] ?? ''
    else if (!token.startsWith('-') && /^https?:\/\//i.test(token)) url = token
  }
  if (!url) return null
  return { method: method || (body.length ? 'POST' : 'GET'), url, headers: headers.join('\n'), body: body.join('&') }
}

function parseFetch(source: string): ParsedRequest | null {
  const start = source.search(/\bfetch\s*\(/)
  const open = source.indexOf('(', start)
  const args = splitTopLevel(source.slice(open + 1, matching(source, open, '(', ')')))
  const url = readString(args[0]?.trim() ?? '')
  if (!url) return null
  const options = args[1] ?? ''
  const methodValue = property(options, 'method')
  const method = readString(methodValue) || methodValue || 'GET'
  const bodyValue = property(options, 'body')
  const body = readString(bodyValue) || parseStringifyBody(bodyValue)
  const headerObject = objectProperty(options, 'headers')
  const headers = headerObject ? Object.entries(parseObject(headerObject)).map(([k, v]) => `${k}: ${v}`).join('\n') : ''
  return { method: method.toUpperCase(), url, headers, body }
}

function parsePowerShell(source: string): ParsedRequest | null {
  const url = argument(source, ['Uri', 'Url'])
  if (!url) return null
  const method = argument(source, ['Method']) || 'GET'
  const body = argument(source, ['Body'])
  const rawHeaders = parameterValue(source, 'Headers')
  const headers = rawHeaders ? Object.entries(parseObject(rawHeaders.replace(/^@\s*/, ''))).map(([k, v]) => `${k}: ${v}`).join('\n') : ''
  const contentType = argument(source, ['ContentType'])
  return { method: method.toUpperCase(), url, headers: contentType && !/^content-type:/im.test(headers) ? `${headers}${headers ? '\n' : ''}Content-Type: ${contentType}` : headers, body }
}

function argument(source: string, names: string[]): string {
  for (const name of names) {
    const value = parameterValue(source, name)
    if (value) return readString(value) || value
  }
  return ''
}

function parameterValue(source: string, name: string): string {
  const match = new RegExp(`(?:^|\\s)-${name}\\s+`, 'i').exec(source)
  if (!match) return ''
  const start = match.index + match[0].length
  const rest = source.slice(start).trimStart()
  if (rest.startsWith("@'") || rest.startsWith('@"')) {
    const end = rest.indexOf(rest[1] + '@', 2)
    return end < 0 ? rest.slice(2).trim() : rest.slice(2, end).trim()
  }
  if (rest.startsWith('@{')) {
    const end = matching(rest, 1, '{', '}')
    return rest.slice(2, end)
  }
  if (rest[0] === '"' || rest[0] === "'") {
    const end = findQuoteEnd(rest, 0)
    return rest.slice(0, end + 1)
  }
  return rest.split(/\s+-[A-Za-z][\w-]*\s+/)[0].trim()
}

function shellTokens(source: string): string[] {
  const result: string[] = []
  let token = ''
  let quote = ''
  for (let i = 0; i < source.length; i++) {
    const c = source[i]
    if (quote) {
      if (c === quote) quote = ''
      else if (c === '\\' && quote === '"' && i + 1 < source.length) token += source[++i]
      else token += c
    } else if (c === '"' || c === "'") quote = c
    else if (/\s/.test(c)) {
      if (token) {
        result.push(token)
        token = ''
      }
    } else token += c
  }
  if (token) result.push(token)
  return result
}

function readString(value: string): string {
  const text = value.trim()
  if (text.length < 2 || !['"', "'", '`'].includes(text[0]) || text.at(-1) !== text[0]) return ''
  if (text[0] === '"') {
    try { return JSON.parse(text) as string } catch { return text.slice(1, -1) }
  }
  return text.slice(1, -1).replace(/\\'/g, "'").replace(/\\`/g, '`')
}

function property(source: string, key: string): string {
  const escaped = key.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  const match = new RegExp(`(?:^|[,\\s])(?:['"]?${escaped}['"]?)\\s*:\\s*`, 'i').exec(source)
  if (!match) return ''
  const value = source.slice(match.index + match[0].length).trimStart()
  if (value.startsWith('{')) return value.slice(0, matching(value, 0, '{', '}') + 1)
  if (value[0] === '"' || value[0] === "'" || value[0] === '`') return value.slice(0, findQuoteEnd(value, 0) + 1)
  let depth = 0
  let quote = ''
  for (let i = 0; i < value.length; i++) {
    const c = value[i]
    if (quote) { if (c === quote && value[i - 1] !== '\\') quote = '' }
    else if (c === '"' || c === "'" || c === '`') quote = c
    else if (c === '{' || c === '[' || c === '(') depth++
    else if (c === '}' || c === ']' || c === ')') {
      if (depth === 0) return value.slice(0, i).trim()
      depth--
    } else if ((c === ',' || c === '\n') && depth === 0) return value.slice(0, i).trim()
  }
  return value.trim()
}

function objectProperty(source: string, key: string): string {
  const value = property(source, key)
  return value.startsWith('{') ? value.slice(1, -1) : ''
}

function parseObject(source: string): Record<string, string> {
  const pairs = splitTopLevel(source)
  const result: Record<string, string> = {}
  for (const pair of pairs) {
    const sep = pair.indexOf(':') >= 0 ? pair.indexOf(':') : pair.indexOf('=')
    if (sep < 0) continue
    const key = readString(pair.slice(0, sep).trim()) || pair.slice(0, sep).trim()
    const value = pair.slice(sep + 1).trim()
    if (key) result[key] = readString(value) || value
  }
  return result
}

function parseStringifyBody(expression: string): string {
  const value = expression.trim()
  if (!value.startsWith('JSON.stringify(')) return ''
  const open = value.indexOf('(')
  const close = matching(value, open, '(', ')')
  if (close !== value.length - 1) return ''
  const parsed = parseJsLiteral(value.slice(open + 1, close))
  return parsed === undefined ? '' : JSON.stringify(parsed)
}

function parseJsLiteral(source: string): unknown {
  const value = source.trim()
  if (value.startsWith('{') && value.endsWith('}')) {
    const object: Record<string, unknown> = {}
    for (const field of splitTopLevel(value.slice(1, -1))) {
      const pair = splitTopLevelPair(field, ':')
      if (!pair) return undefined
      const key = readString(pair[0]) || pair[0].trim()
      const item = parseJsLiteral(pair[1])
      if (!key || item === undefined) return undefined
      object[key] = item
    }
    return object
  }
  if (value.startsWith('[') && value.endsWith(']')) {
    const items = splitTopLevel(value.slice(1, -1)).map(parseJsLiteral)
    return items.some((item) => item === undefined) ? undefined : items
  }
  const string = readString(value)
  if (string || value === '""' || value === "''") return string
  if (value === 'true') return true
  if (value === 'false') return false
  if (value === 'null') return null
  if (/^-?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?$/i.test(value)) return Number(value)
  try { return JSON.parse(value) } catch { return undefined }
}

function splitTopLevelPair(source: string, separator: string): [string, string] | null {
  let quote = ''
  let depth = 0
  for (let i = 0; i < source.length; i++) {
    const c = source[i]
    if (quote) { if (c === quote && source[i - 1] !== '\\') quote = '' }
    else if (c === '"' || c === "'" || c === '`') quote = c
    else if (c === '{' || c === '[' || c === '(') depth++
    else if (c === '}' || c === ']' || c === ')') depth--
    else if (c === separator && depth === 0) return [source.slice(0, i).trim(), source.slice(i + 1).trim()]
  }
  return null
}

function splitTopLevel(source: string): string[] {
  const parts: string[] = []
  let start = 0
  let quote = ''
  let depth = 0
  for (let i = 0; i < source.length; i++) {
    const c = source[i]
    if (quote) { if (c === quote && source[i - 1] !== '\\') quote = '' }
    else if (c === '"' || c === "'" || c === '`') quote = c
    else if (c === '{' || c === '[' || c === '(') depth++
    else if (c === '}' || c === ']' || c === ')') depth--
    else if ((c === ',' || c === ';') && depth === 0) { parts.push(source.slice(start, i).trim()); start = i + 1 }
  }
  parts.push(source.slice(start).trim())
  return parts.filter(Boolean)
}

function matching(source: string, start: number, left: string, right: string): number {
  let depth = 0
  let quote = ''
  for (let i = start; i < source.length; i++) {
    const c = source[i]
    if (quote) { if (c === quote && source[i - 1] !== '\\') quote = '' }
    else if (c === '"' || c === "'" || c === '`') quote = c
    else if (c === left) depth++
    else if (c === right && --depth === 0) return i
  }
  return source.length - 1
}

function findQuoteEnd(source: string, start: number): number {
  for (let i = start + 1; i < source.length; i++) if (source[i] === source[start] && source[i - 1] !== '\\') return i
  return source.length - 1
}
