import { useMemo, useState } from 'react'
import type { HttpHistoryEntry, HttpResponseData } from '../lib/eventReducer'
import {
  HEX_PREVIEW_BYTES,
  downloadResponseBody,
  formatByteSize,
  formatResponseBody,
  hexDump,
  isJsonBody,
  responseBodyBytes,
  responseSizeBytes,
  suggestExportName,
  type BodyViewMode,
} from '../lib/httpResponse'
import { buildMatchSegments, findTextMatches } from '../lib/httpSearch'
import ResponseCompare from './ResponseCompare'

interface ResponsePanelProps {
  resp: HttpResponseData
  onClear: () => void
  history?: HttpHistoryEntry[]
  selectedId?: number | null
  onSelect?: (id: number) => void
}

// formatHistoryLabel 把历史条目渲染为紧凑的「时间 方法 路径」标签，完整 URL 只保留
// 路径与查询串，避免原生 select 选项过长。
function formatHistoryLabel(entry: HttpHistoryEntry): string {
  let target = entry.url
  try {
    const u = new URL(entry.url)
    target = u.pathname === '/' ? u.host : `${u.pathname}${u.search}`
  } catch {
    /* 非完整 URL（如 RPC 直连）保留原样 */
  }
  const text = `${entry.method || 'HTTP'} ${target}`
  return `${entry.time} ${text.length > 64 ? `${text.slice(0, 61)}…` : text}`
}

// 搜索状态绑定到具体响应对象：切换到历史中的另一份响应时自动回到空搜索，
// 避免上一份响应的关键词和命中位置影响新响应。
interface SearchState {
  resp: HttpResponseData
  query: string
  caseSensitive: boolean
  active: number
}

export default function ResponsePanel({
  resp,
  onClear,
  history = [],
  selectedId = null,
  onSelect,
}: ResponsePanelProps) {
  // 二进制响应默认展示 Hex；文本响应保持文本展示。手动切换只对当前这份响应生效，
  // 新响应到达后自动回到默认视图。
  const defaultView: BodyViewMode = resp.binary ? 'hex' : 'text'
  const [override, setOverride] = useState<{ resp: HttpResponseData; view: BodyViewMode } | null>(null)
  const view = override?.resp === resp ? override.view : defaultView
  const setView = (mode: BodyViewMode) => setOverride({ resp, view: mode })

  // JSON 默认缩进展示，可切换到原始文本；同样只对当前响应生效。
  const [rawOverride, setRawOverride] = useState<{ resp: HttpResponseData; raw: boolean } | null>(null)
  const rawJson = rawOverride?.resp === resp ? rawOverride.raw : false

  const [compare, setCompare] = useState(false)
  const [compareBaseId, setCompareBaseId] = useState<number | null>(null)

  const bytes = useMemo(() => responseBodyBytes(resp), [resp])
  const hex = useMemo(() => (view === 'hex' ? hexDump(bytes) : null), [view, bytes])
  const jsonBody = useMemo(() => !resp.binary && isJsonBody(resp.body), [resp])
  const text = useMemo(() => {
    if (view !== 'text') return ''
    if (resp.binary) return new TextDecoder().decode(bytes)
    return rawJson ? resp.body : formatResponseBody(resp.body)
  }, [view, resp, bytes, rawJson])

  const [searchState, setSearchState] = useState<SearchState | null>(null)
  const search: SearchState = searchState?.resp === resp
    ? searchState
    : { resp, query: '', caseSensitive: false, active: 0 }
  const updateSearch = (patch: Partial<Omit<SearchState, 'resp'>>) => {
    setSearchState({ ...search, ...patch })
  }
  const matchResult = useMemo(
    () => findTextMatches(text, search.query, { caseSensitive: search.caseSensitive }),
    [text, search.query, search.caseSensitive],
  )
  const matchTotal = matchResult.indices.length
  const activeMatch = matchTotal > 0 ? ((search.active % matchTotal) + matchTotal) % matchTotal : 0
  const segments = useMemo(() => {
    if (!search.query || matchTotal === 0) return null
    return buildMatchSegments(text, matchResult.indices, search.query.length, activeMatch)
  }, [text, search.query, matchResult, activeMatch, matchTotal])
  const stepMatch = (delta: number) => {
    if (matchTotal === 0) return
    updateSearch({ active: (activeMatch + delta + matchTotal) % matchTotal })
  }

  const size = responseSizeBytes(resp)
  const exportName = suggestExportName(resp.finalUrl, resp.headers, resp.binary)

  const orderedEntries = useMemo(() => [...history].reverse(), [history])
  const currentId = selectedId ?? history.find((entry) => entry.response === resp)?.id ?? null
  const currentIndex = currentId === null ? -1 : history.findIndex((entry) => entry.id === currentId)
  let fallbackBaseId: number | null = null
  if (currentIndex > 0) fallbackBaseId = history[currentIndex - 1].id
  else if (currentIndex === 0 && history.length > 1) fallbackBaseId = history[1].id
  else if (currentIndex < 0 && history.length > 0) {
    const last = history[history.length - 1]
    fallbackBaseId = last.id === currentId ? (history[history.length - 2]?.id ?? null) : last.id
  }
  // 用户显式选择的基准优先；基准与当前项相同时回退到相邻的历史项。
  const explicitBase = history.find((entry) => entry.id === compareBaseId && entry.id !== currentId)
  const baseEntry = explicitBase ?? history.find((entry) => entry.id === fallbackBaseId) ?? null

  const statusColor =
    resp.status < 400 ? 'text-green-700' : resp.status < 500 ? 'text-amber-700' : 'text-red-700'
  const viewButtonClass = (mode: BodyViewMode) =>
    `px-1.5 py-0.5 ${view === mode ? 'bg-zinc-700 text-white' : 'bg-white text-zinc-500 hover:text-zinc-700'}`
  const jsonButtonClass = (active: boolean) =>
    `px-1.5 py-0.5 ${active ? 'bg-zinc-700 text-white' : 'bg-white text-zinc-500 hover:text-zinc-700'}`

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg border border-zinc-200 bg-white">
      <div className="flex items-center gap-3 border-b border-zinc-200 px-3 py-2 text-sm">
        <span className={`font-semibold ${statusColor}`}>{resp.status}</span>
        <span className="min-w-0 truncate text-zinc-500">{resp.statusText}</span>
        <span className="ml-auto shrink-0 text-xs text-zinc-400">{resp.durationMs} ms</span>
        <button
          onClick={() => downloadResponseBody(resp)}
          title={`导出为 ${exportName}`}
          className="shrink-0 text-xs text-zinc-500 hover:text-zinc-800"
        >
          导出 Body
        </button>
        <button onClick={onClear} className="shrink-0 text-xs text-zinc-400 hover:text-zinc-600">
          清空
        </button>
      </div>

      {history.length > 0 && (
        <div className="flex items-center gap-2 border-b border-zinc-200 px-3 py-1.5 text-xs">
          <label className="flex min-w-0 flex-1 items-center gap-1.5 text-zinc-500">
            <span className="shrink-0">历史</span>
            <select
              value={currentId ?? ''}
              onChange={(e) => onSelect?.(Number(e.target.value))}
              className="min-w-0 flex-1 rounded border border-zinc-200 bg-white px-1.5 py-1 text-xs text-zinc-700"
            >
              {orderedEntries.map((entry, index) => (
                <option key={entry.id} value={entry.id}>
                  {`${history.length - index}. ${formatHistoryLabel(entry)}`}
                </option>
              ))}
            </select>
          </label>
          <button
            onClick={() => setCompare((value) => !value)}
            disabled={history.length < 2}
            title={history.length < 2 ? '至少需要两次响应才能对比' : undefined}
            className={`shrink-0 rounded border px-2 py-1 disabled:cursor-not-allowed disabled:opacity-40 ${
              compare
                ? 'border-teal-600 bg-teal-50 text-teal-700'
                : 'border-zinc-200 text-zinc-500 hover:text-zinc-700'
            }`}
          >
            {compare ? '退出对比' : '对比'}
          </button>
        </div>
      )}

      {compare && baseEntry && (
        <div className="flex items-center gap-1.5 border-b border-zinc-200 bg-zinc-50 px-3 py-1.5 text-xs text-zinc-600">
          <span className="shrink-0">对比基准</span>
          <select
            value={baseEntry.id}
            onChange={(e) => setCompareBaseId(Number(e.target.value))}
            className="min-w-0 flex-1 rounded border border-zinc-200 bg-white px-1.5 py-1 text-xs text-zinc-700"
          >
            {orderedEntries
              .filter((entry) => entry.id !== currentId)
              .map((entry) => (
                <option key={entry.id} value={entry.id}>{formatHistoryLabel(entry)}</option>
              ))}
          </select>
        </div>
      )}

      <div className="min-h-0 flex-1 overflow-auto px-3 py-2">
        {compare ? (
          baseEntry ? (
            <ResponseCompare base={baseEntry.response} current={resp} />
          ) : (
            <div className="text-xs text-zinc-400">至少需要两次响应才能对比</div>
          )
        ) : (
          <>
            {resp.finalUrl && (
              <div className="mb-2 truncate text-xs text-zinc-500" title={resp.finalUrl}>
                最终 URL：<span className="font-mono">{resp.finalUrl}</span>
              </div>
            )}
            <div className="mb-2 text-xs text-zinc-500">Headers</div>
            <pre className="mb-3 whitespace-pre-wrap font-mono text-xs text-zinc-600">
              {Object.entries(resp.headers)
                .flatMap(([k, values]) => values.map((v) => `${k}: ${v}`))
                .join('\n')}
            </pre>
            <div className="mb-1 flex flex-wrap items-center gap-2 text-xs text-zinc-500">
              <span>Body</span>
              <span className="text-zinc-400">{formatByteSize(size)}</span>
              {resp.binary && (
                <span className="rounded bg-zinc-100 px-1.5 py-0.5 text-zinc-600">二进制</span>
              )}
              {resp.truncated && (
                <span className="rounded bg-amber-100 px-1.5 py-0.5 text-amber-800">
                  响应体超过 4MB，已截断
                </span>
              )}
              {resp.readError && (
                <span className="rounded bg-red-100 px-1.5 py-0.5 text-red-800">
                  Response body read error: {resp.readError}
                </span>
              )}
              {view === 'text' && jsonBody && (
                <div className="inline-flex overflow-hidden rounded border border-zinc-200">
                  <button onClick={() => setRawOverride({ resp, raw: false })} className={jsonButtonClass(!rawJson)}>
                    格式化
                  </button>
                  <button onClick={() => setRawOverride({ resp, raw: true })} className={jsonButtonClass(rawJson)}>
                    原始
                  </button>
                </div>
              )}
              <div className="ml-auto inline-flex overflow-hidden rounded border border-zinc-200">
                <button onClick={() => setView('text')} className={viewButtonClass('text')}>文本</button>
                <button onClick={() => setView('hex')} className={viewButtonClass('hex')}>Hex</button>
              </div>
            </div>
            {view === 'text' ? (
              <>
                {resp.binary && (
                  <div className="mb-1 text-xs text-amber-700">
                    二进制内容按 UTF-8 解码可能有乱码，建议查看 Hex 或导出。
                  </div>
                )}
                <div className="mb-2 flex flex-wrap items-center gap-1.5 text-xs">
                  <input
                    value={search.query}
                    onChange={(e) => updateSearch({ query: e.target.value, active: 0 })}
                    placeholder="搜索响应体"
                    className="w-40 rounded border border-zinc-200 px-1.5 py-0.5 text-xs text-zinc-700 outline-none focus:border-teal-500"
                  />
                  <label className="flex items-center gap-1 text-zinc-500">
                    <input
                      type="checkbox"
                      checked={search.caseSensitive}
                      onChange={(e) => updateSearch({ caseSensitive: e.target.checked, active: 0 })}
                    />
                    区分大小写
                  </label>
                  {search.query && (
                    <span className="text-zinc-500">
                      {matchTotal > 0
                        ? `${activeMatch + 1}/${matchTotal}${matchResult.limited ? '+' : ''}`
                        : '无匹配'}
                      {matchResult.limited && (
                        <span className="ml-1 text-zinc-400">（仅列出前 {matchTotal} 处）</span>
                      )}
                    </span>
                  )}
                  <button
                    onClick={() => stepMatch(-1)}
                    disabled={matchTotal === 0}
                    className="rounded border border-zinc-200 px-1.5 py-0.5 text-zinc-500 hover:text-zinc-700 disabled:cursor-not-allowed disabled:opacity-40"
                  >
                    上一处
                  </button>
                  <button
                    onClick={() => stepMatch(1)}
                    disabled={matchTotal === 0}
                    className="rounded border border-zinc-200 px-1.5 py-0.5 text-zinc-500 hover:text-zinc-700 disabled:cursor-not-allowed disabled:opacity-40"
                  >
                    下一处
                  </button>
                </div>
                <pre className="whitespace-pre-wrap font-mono text-xs text-zinc-800">
                  {segments
                    ? segments.map((segment, index) => (segment.match ? (
                      <mark
                        key={index}
                        className={segment.active ? 'bg-amber-300 text-zinc-900' : 'bg-yellow-100 text-zinc-900'}
                      >
                        {segment.text}
                      </mark>
                    ) : segment.text))
                    : text}
                </pre>
              </>
            ) : (
              hex && (
                <>
                  {hex.truncated && (
                    <div className="mb-1 text-xs text-amber-700">
                      仅预览前 {formatByteSize(HEX_PREVIEW_BYTES)}，完整内容请导出。
                    </div>
                  )}
                  <pre className="whitespace-pre font-mono text-[11px] leading-4 text-zinc-800">{hex.text}</pre>
                </>
              )
            )}
          </>
        )}
      </div>
    </div>
  )
}
