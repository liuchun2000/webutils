// 响应体文本搜索与高亮分段。
// 超大响应最高 4MB，若匹配数量很多（如搜索单个字符），逐处插入高亮节点会拖慢渲染，
// 因此只保留前 MAX_SEARCH_MATCHES 处匹配并标记 limited；界面提示用户缩小关键词。
export const MAX_SEARCH_MATCHES = 500

export interface TextMatchResult {
  // 匹配在原文中的起始下标（非重叠，按升序），最多 MAX_SEARCH_MATCHES 项。
  indices: number[]
  // 是否还有超出上限的匹配未列出。
  limited: boolean
}

export interface MatchSegment {
  text: string
  match: boolean
  active: boolean
}

function escapeRegExp(literal: string): string {
  return literal.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

// findTextMatches 在 text 中查找 query 的所有非重叠匹配。
// 大小写不敏感使用正则 i 标志，避免对原文 toLowerCase 后下标错位（个别 Unicode 字符变长）。
export function findTextMatches(
  text: string,
  query: string,
  opts: { caseSensitive?: boolean } = {},
): TextMatchResult {
  if (!query || !text) return { indices: [], limited: false }
  const pattern = new RegExp(escapeRegExp(query), opts.caseSensitive ? 'g' : 'gi')
  const indices: number[] = []
  let match = pattern.exec(text)
  while (match) {
    indices.push(match.index)
    if (indices.length === MAX_SEARCH_MATCHES) break
    match = pattern.exec(text)
  }
  // 达到上限后继续探测一次，判断是否还有更多匹配。
  const limited = indices.length === MAX_SEARCH_MATCHES && pattern.exec(text) !== null
  return { indices, limited }
}

// buildMatchSegments 把原文按匹配位置切成普通段与匹配段，并标记当前选中的匹配。
export function buildMatchSegments(
  text: string,
  indices: number[],
  queryLength: number,
  activeIndex: number,
): MatchSegment[] {
  if (queryLength <= 0 || indices.length === 0) {
    return text ? [{ text, match: false, active: false }] : []
  }
  const segments: MatchSegment[] = []
  let cursor = 0
  indices.forEach((start, i) => {
    if (start > cursor) {
      segments.push({ text: text.slice(cursor, start), match: false, active: false })
    }
    const end = Math.min(text.length, start + queryLength)
    if (end > start) {
      segments.push({ text: text.slice(start, end), match: true, active: i === activeIndex })
    }
    cursor = Math.max(cursor, end)
  })
  if (cursor < text.length) {
    segments.push({ text: text.slice(cursor), match: false, active: false })
  }
  return segments
}
