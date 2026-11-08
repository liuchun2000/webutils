import { useApp } from '../store'

export default function StatusBar() {
  const status = useApp((s) => s.status)
  const drivers = useApp((s) => s.drivers)
  const version = useApp((s) => s.version)

  const dot =
    status === 'open' ? 'bg-green-500' : status === 'connecting' ? 'bg-amber-400' : 'bg-red-500'
  const label = status === 'open' ? '已连接' : status === 'connecting' ? '连接中…' : '已断开'

  return (
    <header className="flex items-center gap-3 border-b border-zinc-200 bg-white px-4 py-2">
      <span className="text-sm font-semibold text-zinc-800">webutils</span>
      <span className="rounded bg-zinc-100 px-1.5 py-0.5 text-xs text-zinc-500">v{version || '…'}</span>
      <span className="flex items-center gap-1.5 text-xs text-zinc-500">
        <span className={`inline-block h-2 w-2 rounded-full ${dot}`} />
        {label}
      </span>
      <span className="ml-auto text-xs text-zinc-400">
        驱动：{drivers.length ? drivers.join(' · ') : '…'}
      </span>
    </header>
  )
}
