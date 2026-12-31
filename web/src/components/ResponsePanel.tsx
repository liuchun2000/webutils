import type { HttpResponseData } from '../lib/eventReducer'

export default function ResponsePanel({
  resp,
  onClear,
}: {
  resp: HttpResponseData
  onClear: () => void
}) {
  const statusColor =
    resp.status < 400 ? 'text-green-700' : resp.status < 500 ? 'text-amber-700' : 'text-red-700'
  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg border border-zinc-200 bg-white">
      <div className="flex items-center gap-3 border-b border-zinc-200 px-3 py-2 text-sm">
        <span className={`font-semibold ${statusColor}`}>{resp.status}</span>
        <span className="text-zinc-500">{resp.statusText}</span>
        <span className="ml-auto text-xs text-zinc-400">{resp.durationMs} ms</span>
        <button onClick={onClear} className="text-xs text-zinc-400 hover:text-zinc-600">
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
        </div>
        <pre className="whitespace-pre-wrap font-mono text-xs text-zinc-800">
          {formatBody(resp.body)}
        </pre>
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
