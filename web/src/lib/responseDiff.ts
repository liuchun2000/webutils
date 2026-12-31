// HTTP 响应对比辅助：行级文本差异、响应头差异与响应体比较。
// 纯函数实现，便于单测；大文本与超长响应提供降级出口，避免在浏览器里展开巨型 diff。
import type { HttpResponseData } from './eventReducer'
import { bytesEqual, formatResponseBody, responseBodyBytes } from './httpResponse'

export type DiffLineType = 'same' | 'add' | 'remove'

export interface DiffLine {
  type: DiffLineType
  text: string
}

export type TextDiff =
  | { kind: 'equal' }
  | { kind: 'diff'; lines: DiffLine[]; truncated: boolean }
  | { kind: 'tooLarge' }

// 最多渲染的差异行数与 LCS 表格规模上限：超过时提示用户导出后对比。
export const MAX_DIFF_LINES = 1000
const MAX_DIFF_CELLS = 1_000_000

// diffLines 按行做 LCS 差异比较，相同行标记 same，基准独有标记 remove，
// 当前独有标记 add。行数规模过大时返回 tooLarge，不尝试构建 DP 表。
export function diffLines(base: string, current: string, maxLines = MAX_DIFF_LINES): TextDiff {
  if (base === current) return { kind: 'equal' }
  const a = base.split('\n')
  const b = current.split('\n')
  if (a.length * b.length > MAX_DIFF_CELLS) return { kind: 'tooLarge' }

  const width = b.length + 1
  const dp = new Int32Array((a.length + 1) * width)
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      dp[i * width + j] = a[i] === b[j]
        ? dp[(i + 1) * width + j + 1] + 1
        : Math.max(dp[(i + 1) * width + j], dp[i * width + j + 1])
    }
  }

  const lines: DiffLine[] = []
  let truncated = false
  const push = (type: DiffLineType, text: string): boolean => {
    if (lines.length >= maxLines) {
      truncated = true
      return false
    }
    lines.push({ type, text })
    return true
  }

  let i = 0
  let j = 0
  while (i < a.length && j < b.length) {
    if (a[i] === b[j]) {
      if (!push('same', a[i])) break
      i++
      j++
    } else if (dp[(i + 1) * width + j] >= dp[i * width + j + 1]) {
      if (!push('remove', a[i])) break
      i++
    } else {
      if (!push('add', b[j])) break
      j++
    }
  }
  while (!truncated && i < a.length) {
    if (!push('remove', a[i])) break
    i++
  }
  while (!truncated && j < b.length) {
    if (!push('add', b[j])) break
    j++
  }
  return { kind: 'diff', lines, truncated }
}

export interface HeaderDiff {
  name: string
  base: string[]
  current: string[]
}

function stringArraysEqual(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false
  for (let i = 0; i < a.length; i++) {
    if (a[i] !== b[i]) return false
  }
  return true
}

// diffHeaders 按头名称（不区分大小写）对比两组响应头，返回取值不同的头。
export function diffHeaders(
  base: Record<string, string[]>,
  current: Record<string, string[]>,
): HeaderDiff[] {
  const byName = new Map<string, { name: string; base?: string[]; current?: string[] }>()
  for (const [name, values] of Object.entries(base)) {
    byName.set(name.toLowerCase(), { name, base: values })
  }
  for (const [name, values] of Object.entries(current)) {
    const lower = name.toLowerCase()
    const existing = byName.get(lower)
    if (existing) existing.current = values
    else byName.set(lower, { name, current: values })
  }
  const diffs: HeaderDiff[] = []
  for (const entry of byName.values()) {
    const baseValues = entry.base ?? []
    const currentValues = entry.current ?? []
    if (!stringArraysEqual(baseValues, currentValues)) {
      diffs.push({ name: entry.name, base: baseValues, current: currentValues })
    }
  }
  return diffs.sort((x, y) => x.name.localeCompare(y.name))
}

export type ResponseBodyComparison =
  | { kind: 'text'; diff: TextDiff }
  | { kind: 'binary'; equal: boolean }

// compareResponseBodies 统一判断两份响应体的差异：只要有一方是二进制就只比较原始
// 字节，不展开逐行差异；文本响应在 JSON 格式化后做行级 diff。
export function compareResponseBodies(
  base: HttpResponseData,
  current: HttpResponseData,
): ResponseBodyComparison {
  if (base.binary || current.binary) {
    return {
      kind: 'binary',
      equal: bytesEqual(responseBodyBytes(base), responseBodyBytes(current)),
    }
  }
  if (base.body === current.body) return { kind: 'text', diff: { kind: 'equal' } }
  return {
    kind: 'text',
    diff: diffLines(formatResponseBody(base.body), formatResponseBody(current.body)),
  }
}
