import { lazy, Suspense, useEffect, useRef, useState } from 'react'
import { useApp } from '../store'
import { useSavedValue } from '../lib/savedSettings'
import SshCommandHistory from './SshCommandHistory'
import {
  appendSshCommand,
  deleteSshHistory,
  deleteSshTargetHistory,
  loadSshHistory,
  saveSshHistory,
  sshTarget,
  type SshCommandRecord,
} from '../lib/sshHistory'

const SshTerminal = lazy(() => import('./SshTerminal'))

type Protocol = 'tcp' | 'udp' | 'ws' | 'ssh'

export default function ProtocolConsole({ protocol }: { protocol: Protocol }) {
  const createSession = useApp((s) => s.createSession)
  const sendSession = useApp((s) => s.sendSession)
  const closeSession = useApp((s) => s.closeSession)
  const activeSessionId = useApp((s) => s.activeSessionId)
  const stream = useApp((s) => s.stream)
  const wsFrames = useApp((s) => s.wsFrames)
  const clearStream = useApp((s) => s.clearStream)
  const clearWsFrames = useApp((s) => s.clearWsFrames)
  const [host, setHost] = useSavedValue(`${protocol}.host`, '127.0.0.1')
  const [port, setPort] = useSavedValue(`${protocol}.port`, protocol === 'ssh' ? '22' : protocol === 'ws' ? '8080' : '80')
  const [username, setUsername] = useSavedValue('ssh.username', 'root')
  const [password, setPassword] = useSavedValue('ssh.password', '')
  const [hostKeyFingerprint, setHostKeyFingerprint] = useSavedValue('ssh.hostKeyFingerprint', '')
  const [proxyHost, setProxyHost] = useSavedValue('ssh.proxyHost', '')
  const [proxyPort, setProxyPort] = useSavedValue('ssh.proxyPort', '1080')
  const [proxyUsername, setProxyUsername] = useSavedValue('ssh.proxyUsername', '')
  const [proxyPassword, setProxyPassword] = useSavedValue('ssh.proxyPassword', '')
  const [url, setUrl] = useSavedValue('ws.url', 'ws://127.0.0.1:8080')
  const [heartbeatMs, setHeartbeatMs] = useSavedValue('ws.heartbeatMs', '10000')
  const [heartbeatMessage, setHeartbeatMessage] = useSavedValue('ws.heartbeatMessage', 'ping')
  const [heartbeatResponse, setHeartbeatResponse] = useSavedValue('ws.heartbeatResponse', 'pong')
  const [showHeartbeat, setShowHeartbeat] = useSavedValue('ws.showHeartbeat', false)
  const [wsLocalEcho, setWsLocalEcho] = useSavedValue('ws.localEcho', true)
  const [wsMode, setWsMode] = useSavedValue<'message' | 'shell'>('ws.mode', 'message')
  const [payload, setPayload] = useSavedValue(`${protocol}.payload`, '')
  const [timeoutMs, setTimeoutMs] = useSavedValue(`${protocol}.timeoutMs`, '3000')
  const [input, setInput] = useState('')
  const [connected, setConnected] = useState(false)
  const [paramsOpen, setParamsOpen] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [sshHistory, setSshHistory] = useState<SshCommandRecord[]>(loadSshHistory)
  const sshHistoryRef = useRef(sshHistory)
  const endRef = useRef<HTMLDivElement>(null)
  const framesEndRef = useRef<HTMLDivElement>(null)
  sshHistoryRef.current = sshHistory
  useEffect(() => { endRef.current?.scrollIntoView({ behavior: 'smooth' }) }, [stream.length])
  useEffect(() => { framesEndRef.current?.scrollIntoView({ behavior: 'smooth' }) }, [wsFrames.length])
  useEffect(() => { setConnected(Boolean(activeSessionId)) }, [activeSessionId])

  const connect = async () => {
    setBusy(true); setError('')
    try {
      if (protocol === 'ws') {
        const normalized = /^wss?:\/\//i.test(url) ? url : `${location.protocol === 'https:' ? 'wss' : 'ws'}://${url}`
        await createSession('ws', { url: normalized, mode: wsMode, heartbeatMs: Number(heartbeatMs) || 0, heartbeatMessage, heartbeatResponse, showHeartbeat })
      } else {
        await createSession('ssh', { host, port: Number(port), username, password, hostKeyFingerprint, proxyHost, proxyPort: Number(proxyPort), proxyUsername, proxyPassword })
      }
      setConnected(true)
      setParamsOpen(false)
    } catch (e) { setError(e instanceof Error ? e.message : String(e)) }
    finally { setBusy(false) }
  }
  const disconnect = async () => {
    if (!activeSessionId) return
    try { await closeSession(activeSessionId) } catch (e) { setError(e instanceof Error ? e.message : String(e)) }
    setConnected(false)
    setParamsOpen(true)
  }
  const probe = async () => {
    setBusy(true); setError('')
    try {
      const sid = await createSession(protocol, {})
      await sendSession(sid, { host, port: Number(port), payload, timeoutMs: Number(timeoutMs) })
      await closeSession(sid)
    } catch (e) { setError(e instanceof Error ? e.message : String(e)) }
    finally { setBusy(false) }
  }
  const send = async () => {
    if (!activeSessionId || !input) return
    try { await sendSession(activeSessionId, { message: input }); setInput('') }
    catch (e) { setError(e instanceof Error ? e.message : String(e)) }
  }
  const isProbe = protocol === 'tcp' || protocol === 'udp'
  const target = sshTarget(host, Number(port), username)
  const recordCommand = (command: string) => {
    const next = appendSshCommand(sshHistoryRef.current, target, hostKeyFingerprint, command)
    if (next === sshHistoryRef.current) return
    sshHistoryRef.current = next
    setSshHistory(next)
    saveSshHistory(next)
  }
  const removeCommands = (ids: Set<string>) => {
    const next = deleteSshHistory(sshHistoryRef.current, ids)
    sshHistoryRef.current = next
    setSshHistory(next)
    saveSshHistory(next)
  }
  const removeTarget = (targetKey: string) => {
    const next = deleteSshTargetHistory(sshHistoryRef.current, targetKey)
    sshHistoryRef.current = next
    setSshHistory(next)
    saveSshHistory(next)
  }

  return <div className="flex min-h-0 flex-1 flex-col gap-3">
    {isProbe ? <div className="flex flex-wrap items-end gap-2">
      <Field label="主机"><input value={host} onChange={e => setHost(e.target.value)} className={inputClass} /></Field>
      <Field label="端口"><input type="number" min="1" max="65535" value={port} onChange={e => setPort(e.target.value)} className={`${inputClass} w-24`} /></Field>
      {protocol === 'udp' && <Field label="探测报文"><input value={payload} onChange={e => setPayload(e.target.value)} className={`${inputClass} w-48`} /></Field>}
      <Field label="等待 (ms)"><input type="number" value={timeoutMs} onChange={e => setTimeoutMs(e.target.value)} className={`${inputClass} w-24`} /></Field>
      <button onClick={probe} disabled={busy} className={primaryClass}>{busy ? '探测中…' : '开始探测'}</button>
    </div> : protocol === 'ws' ? <div className="flex flex-wrap items-end gap-2">
      <label className="flex flex-col gap-1 text-xs text-zinc-500">交互风格<select disabled={connected} value={wsMode} onChange={e => { const mode = e.target.value as 'message' | 'shell'; setWsMode(mode); if (mode === 'shell') setShowHeartbeat(false) }} className={inputClass}><option value="message">消息</option><option value="shell">Shell</option></select></label>
      <Field label="WebSocket URL"><input disabled={connected} value={url} onChange={e => setUrl(e.target.value)} placeholder="ws:// 或 wss://" className={`${inputClass} w-72`} /></Field>
      <Field label="心跳周期 (ms)"><input disabled={connected} type="number" min="0" value={heartbeatMs} onChange={e => setHeartbeatMs(e.target.value)} className={`${inputClass} w-28`} /></Field>
      <Field label="心跳内容"><input disabled={connected} value={heartbeatMessage} onChange={e => setHeartbeatMessage(e.target.value)} className={`${inputClass} w-28`} /></Field>
      <Field label="心跳响应屏蔽文本"><input disabled={connected} value={heartbeatResponse} onChange={e => setHeartbeatResponse(e.target.value)} className={`${inputClass} w-28`} /></Field>
      {wsMode === 'shell' ? <><label className="flex h-9 items-center gap-1.5 px-1 text-xs text-zinc-600"><input type="checkbox" checked={wsLocalEcho} onChange={e => setWsLocalEcho(e.target.checked)} />本地回显</label><span className="flex h-9 items-center px-1 text-xs text-zinc-500">Shell 模式固定屏蔽心跳及响应</span></> : <label className="flex h-9 items-center gap-1.5 px-1 text-xs text-zinc-600"><input disabled={connected} type="checkbox" checked={showHeartbeat} onChange={e => setShowHeartbeat(e.target.checked)} />显示心跳及响应</label>}
      <button onClick={connected ? disconnect : connect} disabled={busy} className={primaryClass}>{connected ? '断开' : '连接'}</button>
    </div> : <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-start gap-2">
        <details open={connected ? paramsOpen : true} onToggle={e => connected && setParamsOpen(e.currentTarget.open)} className="min-w-0 flex-1 text-xs text-zinc-600">
          <summary className="cursor-pointer">SSH 连接参数</summary>
          <div className="mt-2 flex flex-wrap items-end gap-2">
            <Field label="主机"><input disabled={connected} value={host} onChange={e => setHost(e.target.value)} className={inputClass} /></Field>
            <Field label="端口"><input disabled={connected} type="number" min="1" max="65535" value={port} onChange={e => setPort(e.target.value)} className={`${inputClass} w-24`} /></Field>
            <Field label="用户名"><input disabled={connected} value={username} onChange={e => setUsername(e.target.value)} className={`${inputClass} w-28`} /></Field>
            <Field label="密码"><input disabled={connected} type="password" value={password} onChange={e => setPassword(e.target.value)} className={`${inputClass} w-36`} /></Field>
            <Field label="SSH 主机指纹"><input disabled={connected} value={hostKeyFingerprint} onChange={e => setHostKeyFingerprint(e.target.value)} placeholder="SHA256:…" className={`${inputClass} w-80`} /></Field>
            <details className="text-xs text-zinc-600"><summary className="cursor-pointer">SOCKS5 代理（可选）</summary>
              <div className="mt-2 flex flex-wrap items-end gap-2">
                <Field label="代理主机"><input disabled={connected} value={proxyHost} onChange={e => setProxyHost(e.target.value)} placeholder="127.0.0.1" className={inputClass} /></Field>
                <Field label="端口"><input disabled={connected} type="number" value={proxyPort} onChange={e => setProxyPort(e.target.value)} className={`${inputClass} w-24`} /></Field>
                <Field label="用户名"><input disabled={connected} value={proxyUsername} onChange={e => setProxyUsername(e.target.value)} className={`${inputClass} w-28`} /></Field>
                <Field label="密码"><input disabled={connected} type="password" value={proxyPassword} onChange={e => setProxyPassword(e.target.value)} className={`${inputClass} w-32`} /></Field>
              </div>
            </details>
          </div>
        </details>
        <button onClick={connected ? disconnect : connect} disabled={busy} className={primaryClass}>{connected ? '断开' : '连接 SSH'}</button>
      </div>
    </div>}

    {error && <div className="text-xs text-red-700">{error}</div>}
    <div className={protocol === 'ws' || protocol === 'ssh' ? 'flex min-h-0 flex-1 flex-col gap-3 lg:flex-row' : 'flex min-h-0 flex-1 flex-col'}>
    <div className={`flex min-h-0 flex-1 flex-col overflow-hidden border border-zinc-200 bg-white ${protocol === 'ws' || protocol === 'ssh' ? 'lg:min-w-0 lg:flex-[2]' : ''}`}>
      <div className="flex items-center justify-between border-b border-zinc-200 px-3 py-2 text-xs text-zinc-500"><span>{protocol === 'tcp' || protocol === 'udp' ? '探测结果' : connected ? '交互会话' : '会话输出'}</span><button onClick={clearStream} className="hover:text-zinc-800">清空</button></div>
      {(protocol === 'ssh' || (protocol === 'ws' && wsMode === 'shell')) ? <Suspense fallback={<div className="min-h-0 flex-1 bg-zinc-950" />}><SshTerminal
        key={activeSessionId ?? 'terminal-idle'}
        sessionId={activeSessionId ?? 'terminal-idle'}
        output={protocol === 'ssh' ? stream : stream.filter(item => item.direction === 'in' && !item.heartbeat)}
        interactive={Boolean(activeSessionId)}
        localEcho={protocol === 'ws' && wsMode === 'shell' && wsLocalEcho}
        onReady={(cols, rows) => protocol === 'ws' && wsMode === 'shell' && activeSessionId
          ? sendSession(activeSessionId, { message: JSON.stringify({ type: 'resize', cols, rows }) })
          : Promise.resolve()}
        onInput={(data) => activeSessionId ? sendSession(activeSessionId, protocol === 'ssh' ? { input: data } : { message: data }) : Promise.resolve()}
        onCommand={protocol === 'ssh' ? recordCommand : undefined}
        onResize={(cols, rows) => activeSessionId && protocol === 'ssh' ? sendSession(activeSessionId, { type: 'resize', cols, rows }) : Promise.resolve()}
        onError={(e) => setError(e instanceof Error ? e.message : String(e))}
      /></Suspense> : <div className="min-h-0 flex-1 overflow-auto bg-zinc-950 p-3 font-mono text-xs leading-5 text-zinc-100">
        {stream.map(item => <div key={item.id} className="whitespace-pre-wrap break-all"><span className="text-zinc-500">[{item.time}]</span>{' '}<span className={item.heartbeat ? 'text-amber-400' : item.direction === 'out' ? 'text-sky-300' : 'text-zinc-100'}>{item.text}</span></div>)}
        {stream.length === 0 && <span className="text-zinc-500">等待连接或探测</span>}<div ref={endRef} />
      </div>}
      {protocol === 'ws' && wsMode === 'message' && <div className="flex gap-2 border-t border-zinc-200 p-2"><input value={input} onChange={e => setInput(e.target.value)} onKeyDown={e => e.key === 'Enter' && send()} disabled={!connected} placeholder="发送消息…" className="min-w-0 flex-1 rounded border border-zinc-300 px-2 py-1.5 font-mono text-sm disabled:bg-zinc-100" /><button onClick={send} disabled={!connected || !input} className={primaryClass}>发送</button></div>}
    </div>
    {protocol === 'ws' && <aside className="flex min-h-[180px] flex-1 flex-col overflow-hidden border border-zinc-200 bg-white lg:min-h-0 lg:w-[360px] lg:flex-none">
      <div className="flex items-center justify-between border-b border-zinc-200 px-3 py-2 text-xs text-zinc-600">
        <span>WebSocket 消息 ({wsFrames.length})</span>
        <button onClick={clearWsFrames} className="hover:text-zinc-900">清空</button>
      </div>
      <div className="min-h-0 flex-1 overflow-auto bg-zinc-950 p-3 font-mono text-xs leading-5 text-zinc-100">
        {wsFrames.map(frame => <div key={frame.id} className="mb-2 border-b border-zinc-800 pb-2 last:border-0">
          <div className="mb-1 flex flex-wrap items-center gap-x-2 text-[11px] text-zinc-400">
            <span className={frame.direction === 'out' ? 'text-sky-300' : 'text-emerald-300'}>{frame.direction === 'out' ? '发送' : '接收'}</span>
            <span>{frame.time}</span>
            <span>{frame.bytes} B</span>
            {frame.binary && <span className="text-amber-300">Binary</span>}
            {frame.heartbeat && <span className="text-amber-300">Heartbeat</span>}
            {frame.control && <span className="text-zinc-400">Control</span>}
          </div>
          <pre className="whitespace-pre-wrap break-all font-mono">{frame.text}</pre>
        </div>)}
        {wsFrames.length === 0 && <span className="text-zinc-500">等待 WebSocket 消息</span>}
        <div ref={framesEndRef} />
      </div>
    </aside>}
    {protocol === 'ssh' && <SshCommandHistory records={sshHistory} onDelete={removeCommands} onDeleteTarget={removeTarget} />}
    </div>
  </div>
}

const inputClass = 'h-9 rounded border border-zinc-300 bg-white px-2 text-sm outline-none focus:border-teal-700'
const primaryClass = 'h-9 rounded bg-teal-800 px-3 text-sm font-medium text-white hover:bg-teal-900 disabled:opacity-50'
function Field({ label, children }: { label: string; children: React.ReactNode }) { return <label className="flex flex-col gap-1 text-xs text-zinc-500">{label}{children}</label> }
