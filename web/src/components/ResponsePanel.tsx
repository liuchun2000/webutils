import { useMemo, useState } from 'react'
import type { HttpResponseData } from '../lib/eventReducer'
import {
  HEX_PREVIEW_BYTES,
  downloadResponseBody,
  formatByteSize,
  hexDump,
  responseBodyBytes,
  suggestExportName,
  type BodyViewMode,
} from '../lib/httpResponse'

export default function ResponsePanel({
  resp,
  onClear,
}: {
  resp: HttpResponseData
  onClear: () => void
}) {
  // 二进制响应默认展示 Hex；文本响应保持文本展示。手动切换只对当前这份响应生效，
  // 新响应到达后自动回到默认视图。
  const defaultView: BodyViewMode = resp.binary ? 'hex' : 'text'
  const [override, setOverride] = useState<{ resp: HttpResponseData; view: BodyViewMode } | null>(null)
  const view = override?.resp === resp ? override.view : defaultView
  const setView = (mode: BodyViewMode) => setOverride({ resp, view: mode })

  const bytes = useMemo(() => responseBodyBytes(resp), [resp])
  const hex = useMemo(() => (view === 'hex' ? hexDump(bytes) : null), [view, bytes])
  const text = useMemo(() => {
    if (view !== 'text') return ''
    if (resp.binary) return new TextDecoder().decode(bytes)
    return formatBody(resp.body)
  }, [view, resp, bytes])
  const size = resp.sizeBytes ?? bytes.length
  const exportName = suggestExportName(resp.finalUrl, resp.headers, resp.binary)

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
      <div className="min-h-0 flex-1 overflow-auto px-3 py-2">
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
      </div>
    </div>
  )
}

function formatBody(body: string): string {
  try {
    return JSON.stringify(JSON.parse(body), null, 2)
  } catch {
    return body
  }
}
