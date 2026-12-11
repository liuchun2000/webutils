// 长连接状态条：贴在输出区底部，始终显示「已连接 / 未连接」。
// 被动断开（远端关闭、网络中断、心跳失败）时附带原因与时间，
// 让用户知道按钮为什么从「断开」复位成了「连接」。
// 开启自动重连的会话不会断开（按钮保持），此时用「连接已中断，正在自动重连」
// 提示底层链路其实掉过，避免看起来一切正常。
import { useApp } from '../store'

export default function ConnectionStatus({ driver }: { driver: string }) {
  const connected = useApp((s) => Boolean(s.activeSessionId))
  const notice = useApp((s) => s.lastDisconnect)
  const linkDown = useApp((s) => s.linkDown)
  const ended = !connected && notice?.driver === driver ? notice : null
  const interrupted = connected && linkDown?.driver === driver ? linkDown : null
  const dot = !connected ? 'bg-zinc-400' : interrupted ? 'bg-amber-500' : 'bg-emerald-600'
  return (
    <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 border-b border-zinc-200 px-3 py-1.5 text-xs">
      <span className={`inline-block h-2 w-2 shrink-0 rounded-full ${dot}`} />
      <span className={!connected ? 'text-zinc-500' : interrupted ? 'text-amber-700' : 'text-emerald-700'}>
        {connected ? '已连接' : '未连接'}
      </span>
      {interrupted && (
        <span className="min-w-0 truncate text-amber-700" title="底层连接已断开，客户端正在后台自动重连">
          · 连接已中断（{interrupted.time}），正在自动重连…
        </span>
      )}
      {ended && (
        <span className="min-w-0 truncate text-zinc-500" title={ended.reason || undefined}>
          · 连接已于 {ended.time} 结束{ended.reason ? `（${ended.reason}）` : ''}，可重新连接
        </span>
      )}
    </div>
  )
}
