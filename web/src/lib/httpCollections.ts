// HTTP 请求集合与环境变量：保存常用请求、按环境替换 {{变量名}}，
// 供 HttpConsole 加载与发送前解析。数据只保存在浏览器 localStorage。
import type { MultipartFieldRow } from './httpMultipart'

export const HTTP_COLLECTIONS_STORAGE_KEY = 'webutils.http.collections'
export const HTTP_COLLECTIONS_VERSION = 1

export interface HttpEnvironmentVariable {
  key: string
  value: string
}

export interface HttpEnvironment {
  id: string
  name: string
  variables: HttpEnvironmentVariable[]
}

export interface HttpRequestDraft {
  method: string
  url: string
  headers: string
  body: string
  bodyMode: 'raw' | 'multipart'
  multipart: MultipartFieldRow[]
  timeoutMs: string
  followRedirects: boolean
  skipTlsVerify: boolean
  stream: boolean
}

export interface SavedHttpRequest extends HttpRequestDraft {
  id: string
  name: string
}

export interface HttpCollectionState {
  version: typeof HTTP_COLLECTIONS_VERSION
  requests: SavedHttpRequest[]
  environments: HttpEnvironment[]
  activeEnvironmentId: string | null
}

export function emptyHttpCollectionState(): HttpCollectionState {
  return { version: HTTP_COLLECTIONS_VERSION, requests: [], environments: [], activeEnvironmentId: null }
}

export function newCollectionId(prefix: string): string {
  const random = typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
    ? crypto.randomUUID()
    : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`
  return `${prefix}-${random}`
}

function asString(value: unknown, fallback = ''): string {
  return typeof value === 'string' ? value : fallback
}

function asBoolean(value: unknown, fallback = false): boolean {
  return typeof value === 'boolean' ? value : fallback
}

function parseMultipartRows(value: unknown): MultipartFieldRow[] {
  if (!Array.isArray(value)) return []
  const rows: MultipartFieldRow[] = []
  for (const raw of value) {
    if (!raw || typeof raw !== 'object') continue
    const row = raw as Record<string, unknown>
    rows.push({
      name: asString(row.name),
      value: asString(row.value),
      isFile: asBoolean(row.isFile),
      fileName: asString(row.fileName),
      contentType: asString(row.contentType),
      base64: asString(row.base64),
    })
  }
  return rows
}

function parseSavedRequest(raw: unknown): SavedHttpRequest | null {
  if (!raw || typeof raw !== 'object') return null
  const row = raw as Record<string, unknown>
  const method = asString(row.method, 'GET')
  const url = asString(row.url)
  const name = asString(row.name).trim() || `${method.toUpperCase()} ${url}`.trim() || 'request'
  const timeoutMs = typeof row.timeoutMs === 'number' ? String(row.timeoutMs) : asString(row.timeoutMs, '30000')
  return {
    id: asString(row.id) || newCollectionId('req'),
    name,
    method,
    url,
    headers: asString(row.headers),
    body: asString(row.body),
    bodyMode: row.bodyMode === 'multipart' ? 'multipart' : 'raw',
    multipart: parseMultipartRows(row.multipart),
    timeoutMs,
    followRedirects: asBoolean(row.followRedirects),
    skipTlsVerify: asBoolean(row.skipTlsVerify),
    stream: asBoolean(row.stream),
  }
}

function parseEnvironment(raw: unknown): HttpEnvironment | null {
  if (!raw || typeof raw !== 'object') return null
  const row = raw as Record<string, unknown>
  const variables: HttpEnvironmentVariable[] = []
  if (Array.isArray(row.variables)) {
    for (const item of row.variables) {
      if (!item || typeof item !== 'object') continue
      const v = item as Record<string, unknown>
      variables.push({ key: asString(v.key), value: asString(v.value) })
    }
  }
  return {
    id: asString(row.id) || newCollectionId('env'),
    name: asString(row.name).trim() || 'environment',
    variables,
  }
}

// parseHttpCollectionState 校验并规整 localStorage 中的数据结构；
// 版本不符或结构不是对象时返回空状态，避免旧数据或损坏内容导致面板崩溃。
export function parseHttpCollectionState(raw: unknown): HttpCollectionState {
  if (!raw || typeof raw !== 'object') return emptyHttpCollectionState()
  const row = raw as Record<string, unknown>
  if (row.version !== HTTP_COLLECTIONS_VERSION) return emptyHttpCollectionState()
  const requests: SavedHttpRequest[] = []
  if (Array.isArray(row.requests)) {
    for (const item of row.requests) {
      const parsed = parseSavedRequest(item)
      if (parsed) requests.push(parsed)
    }
  }
  const environments: HttpEnvironment[] = []
  if (Array.isArray(row.environments)) {
    for (const item of row.environments) {
      const parsed = parseEnvironment(item)
      if (parsed) environments.push(parsed)
    }
  }
  const activeId = typeof row.activeEnvironmentId === 'string' ? row.activeEnvironmentId : null
  const activeEnvironmentId = activeId && environments.some((env) => env.id === activeId) ? activeId : null
  return { version: HTTP_COLLECTIONS_VERSION, requests, environments, activeEnvironmentId }
}

export function loadHttpCollections(): HttpCollectionState {
  try {
    if (typeof localStorage === 'undefined') return emptyHttpCollectionState()
    const raw = localStorage.getItem(HTTP_COLLECTIONS_STORAGE_KEY)
    if (!raw) return emptyHttpCollectionState()
    return parseHttpCollectionState(JSON.parse(raw) as unknown)
  } catch {
    return emptyHttpCollectionState()
  }
}

// saveHttpCollections 写入 localStorage，存储不可用或超出配额时返回 false 由调用方提示。
export function saveHttpCollections(state: HttpCollectionState): boolean {
  try {
    if (typeof localStorage === 'undefined') return false
    localStorage.setItem(HTTP_COLLECTIONS_STORAGE_KEY, JSON.stringify(state))
    return true
  } catch {
    return false
  }
}

// applyHttpVariables 把文本中的 {{变量名}} 替换为当前环境变量值。
// 未定义的变量保持原样并收集到 missing（去重），由调用方决定是否阻止发送。
export function applyHttpVariables(template: string, vars: Record<string, string>): { text: string; missing: string[] } {
  const missing: string[] = []
  const text = template.replace(/\{\{\s*([^{}\s]+)\s*\}\}/g, (match, rawName: string) => {
    if (Object.prototype.hasOwnProperty.call(vars, rawName)) return vars[rawName]
    if (!missing.includes(rawName)) missing.push(rawName)
    return match
  })
  return { text, missing }
}

export function environmentVariables(env: HttpEnvironment | undefined): Record<string, string> {
  const vars: Record<string, string> = {}
  if (!env) return vars
  for (const item of env.variables) {
    const key = item.key.trim()
    if (key) vars[key] = item.value
  }
  return vars
}

// resolveHttpRequestDraft 在发送前对 URL、Headers、Body 与 multipart 文本字段做变量替换；
// 文件字段的文件名与 Base64 内容保持原样，避免把二进制内容当模板解析。
export function resolveHttpRequestDraft(
  draft: HttpRequestDraft,
  vars: Record<string, string>,
): { draft: HttpRequestDraft; missing: string[] } {
  const missing: string[] = []
  const collect = (result: { text: string; missing: string[] }): string => {
    for (const name of result.missing) {
      if (!missing.includes(name)) missing.push(name)
    }
    return result.text
  }
  const url = collect(applyHttpVariables(draft.url, vars))
  const headers = collect(applyHttpVariables(draft.headers, vars))
  const body = collect(applyHttpVariables(draft.body, vars))
  const multipart = draft.multipart.map((row) => {
    const name = collect(applyHttpVariables(row.name, vars))
    const contentType = collect(applyHttpVariables(row.contentType, vars))
    if (row.isFile) return { ...row, name, contentType }
    return { ...row, name, contentType, value: collect(applyHttpVariables(row.value, vars)) }
  })
  return {
    draft: { ...draft, url, headers, body, multipart },
    missing,
  }
}

export function formatMissingVariables(missing: string[]): string {
  return missing.map((name) => `{{${name}}}`).join(', ')
}

// prepareHttpRequestDraft 按当前环境准备发送草稿：未选中环境时原样返回，
// 保留 {{...}} 字面量（普通调试请求里的模板文本不会被误拦）；选中环境时
// 替换变量并返回未定义变量列表，供调用方阻止发送并提示。
export function prepareHttpRequestDraft(
  draft: HttpRequestDraft,
  activeEnv: HttpEnvironment | undefined,
): { draft: HttpRequestDraft; missing: string[] } {
  if (!activeEnv) return { draft, missing: [] }
  return resolveHttpRequestDraft(draft, environmentVariables(activeEnv))
}

export function addEnvironment(
  state: HttpCollectionState,
  name: string,
): { state: HttpCollectionState; environment: HttpEnvironment } {
  const environment: HttpEnvironment = {
    id: newCollectionId('env'),
    name: name.trim() || 'New environment',
    variables: [],
  }
  return {
    environment,
    state: {
      ...state,
      environments: [...state.environments, environment],
      activeEnvironmentId: state.activeEnvironmentId ?? environment.id,
    },
  }
}

export function updateEnvironment(
  state: HttpCollectionState,
  id: string,
  patch: Partial<Pick<HttpEnvironment, 'name' | 'variables'>>,
): HttpCollectionState {
  return {
    ...state,
    environments: state.environments.map((env) => (env.id === id ? { ...env, ...patch } : env)),
  }
}

export function deleteEnvironment(state: HttpCollectionState, id: string): HttpCollectionState {
  return {
    ...state,
    environments: state.environments.filter((env) => env.id !== id),
    activeEnvironmentId: state.activeEnvironmentId === id ? null : state.activeEnvironmentId,
  }
}

export function setActiveEnvironment(state: HttpCollectionState, id: string | null): HttpCollectionState {
  const activeEnvironmentId = id && state.environments.some((env) => env.id === id) ? id : null
  return { ...state, activeEnvironmentId }
}

export function saveRequest(state: HttpCollectionState, request: SavedHttpRequest): HttpCollectionState {
  const exists = state.requests.some((item) => item.id === request.id)
  return {
    ...state,
    requests: exists
      ? state.requests.map((item) => (item.id === request.id ? request : item))
      : [...state.requests, request],
  }
}

export function deleteRequest(state: HttpCollectionState, id: string): HttpCollectionState {
  return { ...state, requests: state.requests.filter((item) => item.id !== id) }
}
