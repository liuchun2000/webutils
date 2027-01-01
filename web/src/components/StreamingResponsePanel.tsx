// 流式 HTTP 响应面板：完整响应到达前展示状态、Headers 与逐步累积的响应体预览。
// 可直接保存已接收到的原始字节，不必等完整响应或受预览文本上限影响。
import { MAX_HTTP_STREAM_PREVIEW_CHARS, type HttpStreamingState } from '../lib/eventReducer'
import { downloadStreamingBody, formatByteSize } from '../lib/httpResponse'

interface StreamingResponsePanelProps {
  streaming: HttpStreamingState
}

export default function StreamingResponsePanel({ streaming }: StreamingResponsePanelProps) {
  const statusColor =
    streaming.status < 400 ? 'text-green-700' : streaming.status < 500 ? 'text-amber-700' : 'text-red-700'
  const receivedBytes = streaming.chunks.reduce((sum, chunk) => sum + chunk.length, 0)
  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg border border-zinc-200 bg-white">
      <div className="flex items-center gap-3 border-b border-zinc-200 px-3 py-2 text-sm">
        <span className={`font-semibold ${statusColor}`}>{streaming.status || '—'}</span>
        <span className="min-w-0 truncate text-zinc-500">{streaming.statusText}</span>
        <span className="ml-auto shrink-0 rounded bg-teal-50 px-1.5 py-0.5 text-xs text-teal-700">流式接收中…</span>
        <button
          onClick={() => downloadStreamingBody(streaming)}
          disabled={receivedBytes === 0}
          title="保存当前已接收的原始字节（服务端最多下发 4MB）"
          className="shrink-0 text-xs text-zinc-500 hover:text-zinc-800 disabled:cursor-not-allowed disabled:opacity-40"
        >
          保存到文件
        </button>
        <span className="shrink-0 text-xs text-zinc-400">{formatByteSize(streaming.bytes)}</span>
      </div>
      <div className="min-h-0 flex-1 overflow-auto px-3 py-2">
        {streaming.finalUrl && (
          <div className="mb-2 truncate text-xs text-zinc-500" title={streaming.finalUrl}>
            最终 URL：<span className="font-mono">{streaming.finalUrl}</span>
          </div>
        )}
        <div className="mb-2 text-xs text-zinc-500">Headers</div>
        <pre className="mb-3 whitespace-pre-wrap font-mono text-xs text-zinc-600">
          {Object.entries(streaming.headers)
            .flatMap(([k, values]) => values.map((v) => `${k}: ${v}`))
            .join('\n')}
        </pre>
        <div className="mb-1 flex flex-wrap items-center gap-2 text-xs text-zinc-500">
          <span>Body 预览</span>
          <span className="text-zinc-400">按 UTF-8 解码，最终以完整响应为准</span>
          {streaming.previewTruncated && (
            <span className="rounded bg-amber-100 px-1.5 py-0.5 text-amber-800">
              仅预览前 {formatByteSize(MAX_HTTP_STREAM_PREVIEW_CHARS)}
            </span>
          )}
        </div>
        <pre className="whitespace-pre-wrap font-mono text-xs text-zinc-800">{streaming.text}</pre>
      </div>
    </div>
  )
}
