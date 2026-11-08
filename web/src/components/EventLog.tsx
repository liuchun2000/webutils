import { useEffect, useRef } from 'react'
import { useApp } from '../store'

export default function EventLog() {
  const logs = useApp((s) => s.logs)
  const clearLogs = useApp((s) => s.clearLogs)
  const bottomRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: 'smooth' })
  }, [logs.length])

  return (
    <div className="flex min-h-0 flex-1 flex-col rounded-lg border border-zinc-200 bg-white">
      <div className="flex items-center justify-between border-b border-zinc-200 px-3 py-2">
        <span className="text-sm font-medium text-zinc-700">事件日志</span>
        <button onClick={clearLogs} className="text-xs text-zinc-400 hover:text-zinc-600">
          清空
        </button>
      </div>
      <div className="min-h-0 flex-1 overflow-auto px-3 py-2 font-mono text-xs leading-5">
        {logs.length === 0 && <div className="text-zinc-400">暂无事件</div>}
        {logs.map((l) => (
          <div key={l.id} className="whitespace-pre-wrap break-all">
            <span className="text-zinc-400">{l.time}</span>{' '}
            <span
              className={
                l.kind === 'error'
                  ? 'text-red-600'
                  : l.kind === 'event'
                    ? 'text-teal-700'
                    : 'text-zinc-600'
              }
            >
              {l.text}
            </span>
          </div>
        ))}
        <div ref={bottomRef} />
      </div>
    </div>
  )
}
