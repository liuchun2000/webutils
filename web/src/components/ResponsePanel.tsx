import { useMemo, useState } from 'react'
import type { HttpHistoryEntry, HttpResponseData } from '../lib/eventReducer'
import {
  HEX_PREVIEW_BYTES,
  downloadResponseBody,
  formatByteSize,
  formatResponseBody,
  hexDump,
  responseBodyBytes,
  responseSizeBytes,
  suggestExportName,
  type BodyViewMode,
} from '../lib/httpResponse'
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

  const [compare, setCompare] = useState(false)
  const [compareBaseId, setCompareBaseId] = useState<number | null>(null)

  const bytes = useMemo(() => responseBodyBytes(resp), [resp])
  const hex = useMemo(() => (view === 'hex' ? hexDump(bytes) : null), [view, bytes])
  const text = useMemo(() => {
    if (view !== 'text') return ''
    if (resp.binary) return new TextDecoder().decode(bytes)
    return formatResponseBody(resp.body)
  }, [view, resp, bytes])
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
                <pre className="whitespace-pre-wrap font-mono text-xs text-zinc-800">{text}</pre>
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
