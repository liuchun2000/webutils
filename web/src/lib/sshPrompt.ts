// 常见 shell 提示符结尾字符。终端只能拿到屏幕文本，没有 shell 集成的协议标记，
// 因此用保守的行形态判断“这一行像不像提示符”：满足条件才建立快照并记录回车命令，
// 避免把 cat/heredoc 等顶格输入误记为历史命令。
export const DEFAULT_PROMPT_SUFFIX_CHARS = ['$', '#', '%', '>', '❯', '»', '➜', ']'] as const

// 合并预置字符与用户在 SSH 连接参数中追加的自定义结尾字符（按字符匹配，忽略空白）。
export function buildPromptSuffixSet(extra: string): Set<string> {
  const chars = new Set<string>(DEFAULT_PROMPT_SUFFIX_CHARS)
  for (const ch of Array.from(extra)) {
    if (!/\s/.test(ch)) chars.add(ch)
  }
  return chars
}

// 判断屏幕行能否作为提示符快照：
// - 行必须非空，且不能有前导空白（顶格输入通常不是提示符行）；
// - 去掉尾部空白后，最后一个字符须在提示符结尾字符集合中（常见提示符多以 $ # % > 等结尾）。
export function isPromptLine(line: string | null, suffixes: ReadonlySet<string>): boolean {
  if (!line) return false
  const content = line.trimEnd()
  if (content === '' || content !== content.trimStart()) return false
  const chars = Array.from(content)
  return suffixes.has(chars[chars.length - 1])
}
