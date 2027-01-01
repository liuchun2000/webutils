import { lazy, Suspense, useEffect, useRef, useState } from 'react'
import { useApp, subscribeSshOutput } from '../store'
import { useSavedValue } from '../lib/savedSettings'
import { buildSshAuthConfig, normalizeSshAuthMethod } from '../lib/sshAuthConfig'
import { EMPTY_SAVED_PASSWORDS, updateSavedPasswords } from '../lib/sshSavedPasswords'
import { rpc } from '../lib/rpc'
import { toProxyPayload } from '../lib/proxy'
import { parseSingleHeaderLines } from '../lib/headerLines'
import { normalizeBase64 } from '../lib/base64'
import { buildWsSendPayload } from '../lib/wsSend'
import { ProxyFields, useProxyState } from './ProxyFields'
import ConnectionStatus from './ConnectionStatus'
import SshCommandHistory from './SshCommandHistory'
import SshConnectionHistory from './SshConnectionHistory'
import {
  deleteSshConnection,
  loadSshConnectionHistory,
  saveSshConnectionHistory,
  updateSshConnectionNote,
  upsertSshConnection,
  type SshConnectionRecord,
} from '../lib/sshConnectionHistory'
import {
  appendSshCommand,
  deleteSshHistory,
  deleteSshTargetHistory,
  loadSshHistory,
  saveSshHistory,
  sshTarget,
  type SshCommandRecord,
} from '../lib/sshHistory'
import {
  knownHostKey,
  loadLegacyKnownHosts,
  parseHostKeyChallenge,
  takeLegacyKnownHost,
  type HostKeyChallenge,
} from '../lib/sshKnownHosts'
import type { SshTerminalHandle } from './SshTerminal'

const SshTerminal = lazy(() => import('./SshTerminal'))

const fetchKnownHosts = async (): Promise<Record<string, string>> => {
  try {
    const res = await rpc.call<{ keys: Record<string, string> }>('ssh.knownHosts')
    return res.keys ?? {}
  } catch {
    return {}
  }
}

type Protocol = 'tcp' | 'udp' | 'ws' | 'ssh'

export default function ProtocolConsole() {
  const protocol = useApp((s) => s.activeDriver) as Protocol
  const createSession = useApp((s) => s.createSession)
  const sendSession = useApp((s) => s.sendSession)
  const closeSession = useApp((s) => s.closeSession)
  const activeSessionId = useApp((s) => s.activeSessionId)
  // 连接状态直接由当前会话派生，避免再用 state + effect 镜像。
  const connected = Boolean(activeSessionId)
  const stream = useApp((s) => s.stream)
  const frames = useApp((s) => s.frames)
  const clearStream = useApp((s) => s.clearStream)
  const clearFrames = useApp((s) => s.clearFrames)
  const wsFrames = frames.filter((f) => f.sessionId === activeSessionId)
  const [host, setHost] = useSavedValue(`${protocol}.host`, '127.0.0.1')
  const [port, setPort] = useSavedValue(`${protocol}.port`, protocol === 'ssh' ? '22' : protocol === 'ws' ? '8080' : '80')
  const [username, setUsername] = useSavedValue('ssh.username', 'root')
  const [savedAuthMethod, setSavedAuthMethod] = useSavedValue('ssh.authMethod', 'password')
  const authMethod = normalizeSshAuthMethod(savedAuthMethod)
  const [savedPasswords, setSavedPasswords] = useSavedValue<Record<string, string>>('ssh.savedPasswords', EMPTY_SAVED_PASSWORDS)
  const target = sshTarget(host, Number(port), username)
  // 密码框以「当前目标 + 已保存凭据快照」为基准：切换目标或凭据变化（如清除已保存凭据）时
  // 直接回落到对应已保存密码，用户输入只覆盖当前基准，无需在 effect 中同步 state。
  const [passwordEdit, setPasswordEdit] = useState<{ key: string; saved: Record<string, string>; value: string } | null>(null)
  const password = passwordEdit && passwordEdit.key === target.key && passwordEdit.saved === savedPasswords
    ? passwordEdit.value
    : savedPasswords[target.key] ?? ''
  const setPassword = (value: string) => setPasswordEdit({ key: target.key, saved: savedPasswords, value })
  // 私钥与口令只保留在当前页面内存，不写入 localStorage 或连接历史。
  const [privateKey, setPrivateKey] = useState('')
  const [privateKeyPassphrase, setPrivateKeyPassphrase] = useState('')
  const [hostKeyFingerprint, setHostKeyFingerprint] = useSavedValue('ssh.hostKeyFingerprint', '')
  const [sshPromptSuffixes, setSshPromptSuffixes] = useSavedValue('ssh.customPromptSuffixes', '')
  // SSH 代理参数使用扁平存储键（ssh.proxyEnabled 等），提交时统一转换为嵌套 proxy 字段。
  const [proxyState, proxySetters] = useProxyState(protocol, protocol === 'ssh')
  const [url, setUrl] = useSavedValue('ws.url', 'ws://127.0.0.1:8080')
  const [heartbeatMs, setHeartbeatMs] = useSavedValue('ws.heartbeatMs', '10000')
  const [heartbeatMessage, setHeartbeatMessage] = useSavedValue('ws.heartbeatMessage', 'ping')
  const [heartbeatResponse, setHeartbeatResponse] = useSavedValue('ws.heartbeatResponse', 'pong')
  const [showHeartbeat, setShowHeartbeat] = useSavedValue('ws.showHeartbeat', false)
  const [wsSkipTlsVerify, setWsSkipTlsVerify] = useSavedValue('ws.skipTlsVerify', false)
  const [wsHeaders, setWsHeaders] = useSavedValue('ws.headers', '')
  const [wsLocalEcho, setWsLocalEcho] = useSavedValue('ws.localEcho', true)
  const [wsMode, setWsMode] = useSavedValue<'message' | 'shell'>('ws.mode', 'message')
  const [wsBinary, setWsBinary] = useSavedValue('ws.binary', false)
  const [payload, setPayload] = useSavedValue(`${protocol}.payload`, '')
  const [udpBinary, setUdpBinary] = useSavedValue('udp.binary', false)
  const [timeoutMs, setTimeoutMs] = useSavedValue(`${protocol}.timeoutMs`, '3000')
  const [input, setInput] = useState('')
  const [paramsOpen, setParamsOpen] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [hostKeyChallenge, setHostKeyChallenge] = useState<HostKeyChallenge | null>(null)
  const [sshHistory, setSshHistory] = useState<SshCommandRecord[]>(loadSshHistory)
  const sshHistoryRef = useRef(sshHistory)
  const [connectionHistory, setConnectionHistory] = useState<SshConnectionRecord[]>(loadSshConnectionHistory)
  const connectionHistoryRef = useRef(connectionHistory)
  const [runningCommandId, setRunningCommandId] = useState<string | null>(null)
  const activeFingerprintRef = useRef('')
  const terminalRef = useRef<SshTerminalHandle>(null)
  const endRef = useRef<HTMLDivElement>(null)
  const framesEndRef = useRef<HTMLDivElement>(null)
  // 每次状态更新都会同步写 ref，这里在提交后再对齐一次，避免将来漏写时读过时值。
  useEffect(() => { sshHistoryRef.current = sshHistory }, [sshHistory])
  useEffect(() => { connectionHistoryRef.current = connectionHistory }, [connectionHistory])
  useEffect(() => { endRef.current?.scrollIntoView({ behavior: 'smooth' }) }, [stream.length])
  useEffect(() => { framesEndRef.current?.scrollIntoView({ behavior: 'smooth' }) }, [wsFrames.length])

  const connect = async (confirmedFingerprint?: string) => {
    setBusy(true); setError(''); setNotice(''); setHostKeyChallenge(null)
    try {
      if (protocol === 'ws') {
        const normalized = /^wss?:\/\//i.test(url) ? url : `${location.protocol === 'https:' ? 'wss' : 'ws'}://${url}`
        await createSession('ws', { url: normalized, mode: wsMode, heartbeatMs: Number(heartbeatMs) || 0, heartbeatMessage, heartbeatResponse, showHeartbeat, skipTlsVerify: wsSkipTlsVerify, headers: parseSingleHeaderLines(wsHeaders), proxy: toProxyPayload(proxyState) })
      } else {
        const proxy = toProxyPayload(proxyState)
        const key = knownHostKey(host, Number(port))
        const known = (await fetchKnownHosts())[key] ?? ''
        const manual = hostKeyFingerprint.trim()
        // 后端信任库是权威源；仅当后端无记录时把旧 localStorage 指纹作为严格校验值迁移。
        const legacy = !known && !confirmedFingerprint ? loadLegacyKnownHosts()[key] ?? '' : ''
        const strict = manual !== '' || confirmedFingerprint !== undefined
        const initialFingerprint = confirmedFingerprint ?? manual ?? legacy
        let effectiveFingerprint = initialFingerprint
        const authConfig = buildSshAuthConfig({ authMethod, password, privateKey, privateKeyPassphrase })
        const sshConfig = (fp: string) => ({
          host, port: Number(port), username, ...authConfig, hostKeyFingerprint: fp, proxy,
        })
        try {
          await createSession('ssh', sshConfig(initialFingerprint))
        } catch (e) {
          const msg = e instanceof Error ? e.message : String(e)
          const challenge = parseHostKeyChallenge(msg)
          // 迁移旧指纹时发现服务器指纹已变，同样按变更阻断，不静默覆盖旧信任。
          if (legacy && !manual && challenge?.kind === 'mismatch') {
            setHostKeyChallenge({ kind: 'changed', expected: legacy, actual: challenge.actual })
            return
          }
          if (strict || !challenge || challenge.kind !== 'changed') throw e
          // 指纹变更必须显式确认：不写信任库、不保存连接历史。
          setHostKeyChallenge(challenge)
          return
        }
        if (legacy || known) takeLegacyKnownHost(host, Number(port))
        if (confirmedFingerprint) {
          effectiveFingerprint = confirmedFingerprint
          setHostKeyFingerprint('')
          setNotice(`已更新并信任主机指纹 ${confirmedFingerprint}`)
        } else if (!known && !manual && !legacy) {
          effectiveFingerprint = (await fetchKnownHosts())[key] ?? ''
          if (effectiveFingerprint) setNotice(`已记住主机指纹 ${effectiveFingerprint}，可按需与服务器管理员核对`)
        }
        activeFingerprintRef.current = effectiveFingerprint
        // createSession 返回表示 TCP、SSH 握手、PTY 与 Shell 均已完成。
        if (authMethod === 'password') {
          setSavedPasswords(updateSavedPasswords(savedPasswords, host, Number(port), username, password))
        }
        const next = upsertSshConnection(connectionHistoryRef.current, {
          host, port: Number(port), username, authMethod,
          hostKeyFingerprint: effectiveFingerprint, proxy,
        })
        connectionHistoryRef.current = next
        setConnectionHistory(next)
        saveSshConnectionHistory(next)
      }
      setParamsOpen(false)
    } catch (e) { setError(e instanceof Error ? e.message : String(e)) }
    finally { setBusy(false) }
  }
  const disconnect = async () => {
    if (!activeSessionId) return
    try { await closeSession(activeSessionId) } catch (e) { setError(e instanceof Error ? e.message : String(e)) }
    setParamsOpen(true)
  }
  const probe = async () => {
    setBusy(true); setError('')
    try {
      const probeData: Record<string, unknown> = { host, port: Number(port), timeoutMs: Number(timeoutMs) }
      if (protocol === 'udp' && udpBinary) {
        const normalized = normalizeBase64(payload)
        if (normalized === null) { setError('binary content must be valid Base64 text'); return }
        probeData.binary = true
        probeData.base64 = normalized
      } else {
        probeData.payload = payload
      }
      // TCP 驱动在 Open 阶段解析代理；UDP 不支持代理，不传该字段。
      const sessionConfig = protocol === 'tcp' ? { proxy: toProxyPayload(proxyState) } : {}
      const sid = await createSession(protocol, sessionConfig)
      await sendSession(sid, probeData)
      // 探测结果由异步事件推送，关闭会话时保留 stream，否则结果会被清空。
      await closeSession(sid, true)
    } catch (e) { setError(e instanceof Error ? e.message : String(e)) }
    finally { setBusy(false) }
  }
  const send = async () => {
    if (!activeSessionId || !input) return
    const built = buildWsSendPayload(input, wsBinary)
    if (!built.ok) { setError(built.error); return }
    try { await sendSession(activeSessionId, built.payload); setInput(''); setError('') }
    catch (e) { setError(e instanceof Error ? e.message : String(e)) }
  }
  const isProbe = protocol === 'tcp' || protocol === 'udp'
  const recordCommand = (command: string) => {
    const fingerprint = activeFingerprintRef.current || hostKeyFingerprint.trim()
    const next = appendSshCommand(sshHistoryRef.current, target, fingerprint, command)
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
  const persistConnectionHistory = (records: SshConnectionRecord[]) => {
    connectionHistoryRef.current = records
    setConnectionHistory(records)
    saveSshConnectionHistory(records)
  }
  const selectConnection = (record: SshConnectionRecord) => {
    setHost(record.host)
    setPort(String(record.port))
    setUsername(record.username)
    setSavedAuthMethod(normalizeSshAuthMethod(record.authMethod))
    // 手动输入框留空，由后端信任库按目标校验主机指纹。
    setHostKeyFingerprint('')
    if (record.proxy) {
      proxySetters.setEnabled(true)
      proxySetters.setType(record.proxy.type)
      proxySetters.setHost(record.proxy.host)
      proxySetters.setPort(String(record.proxy.port))
      proxySetters.setUsername(record.proxy.username)
    } else {
      proxySetters.setEnabled(false)
      proxySetters.setType('socks5h')
      proxySetters.setHost('')
      proxySetters.setPort('1080')
      proxySetters.setUsername('')
    }
  }
  const runHistoryCommand = async (record: SshCommandRecord) => {
    if (!activeSessionId || runningCommandId || record.targetKey !== target.key) return
    if (!window.confirm(`将在 ${target.label} 执行：\n${record.command}`)) return
    setRunningCommandId(record.id)
    setError('')
    try {
      await terminalRef.current?.runCommand(record.command)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setRunningCommandId(null)
    }
  }

  return <div className="flex min-h-0 flex-1 flex-col gap-3">
    {isProbe ? <div className="flex flex-wrap items-end gap-2">
      <Field label="主机"><input value={host} onChange={e => setHost(e.target.value)} className={inputClass} /></Field>
      <Field label="端口"><input type="number" min="1" max="65535" value={port} onChange={e => setPort(e.target.value)} className={`${inputClass} w-24`} /></Field>
      {protocol === 'udp' && <>
        <Field label="探测报文"><input value={payload} onChange={e => setPayload(e.target.value)} placeholder={udpBinary ? 'Base64 内容…' : ''} className={`${inputClass} w-48`} /></Field>
        <label className="flex h-9 items-center gap-1.5 px-1 text-xs text-zinc-600"><input type="checkbox" checked={udpBinary} onChange={e => setUdpBinary(e.target.checked)} />二进制</label>
      </>}
      <Field label="等待 (ms)"><input type="number" value={timeoutMs} onChange={e => setTimeoutMs(e.target.value)} className={`${inputClass} w-24`} /></Field>
      <button onClick={probe} disabled={busy} className={primaryClass}>{busy ? '探测中…' : '开始探测'}</button>
      {protocol === 'tcp' && <ProxyFields state={proxyState} setters={proxySetters} summary="启用代理（TCP 经 CONNECT / SOCKS5 隧道）" />}
    </div> : protocol === 'ws' ? <div className="flex flex-wrap items-end gap-2">
      <label className="flex flex-col gap-1 text-xs text-zinc-500">交互风格<select disabled={connected} value={wsMode} onChange={e => { const mode = e.target.value as 'message' | 'shell'; setWsMode(mode); if (mode === 'shell') setShowHeartbeat(false) }} className={inputClass}><option value="message">消息</option><option value="shell">Shell</option></select></label>
      <Field label="WebSocket URL"><input disabled={connected} value={url} onChange={e => setUrl(e.target.value)} placeholder="ws:// 或 wss://" className={`${inputClass} w-72`} /></Field>
      <Field label="心跳周期 (ms)"><input disabled={connected} type="number" min="0" value={heartbeatMs} onChange={e => setHeartbeatMs(e.target.value)} className={`${inputClass} w-28`} /></Field>
      <Field label="心跳内容"><input disabled={connected} value={heartbeatMessage} onChange={e => setHeartbeatMessage(e.target.value)} className={`${inputClass} w-28`} /></Field>
      <Field label="心跳响应屏蔽文本"><input disabled={connected} value={heartbeatResponse} onChange={e => setHeartbeatResponse(e.target.value)} className={`${inputClass} w-28`} /></Field>
      <Field label="握手 Headers（每行 key: value）"><textarea disabled={connected} value={wsHeaders} onChange={e => setWsHeaders(e.target.value)} rows={1} spellCheck={false} placeholder="Authorization: Bearer …" className="h-9 w-56 resize-none rounded border border-zinc-300 bg-white px-2 py-1 font-mono text-xs outline-none focus:border-teal-700 disabled:bg-zinc-100" /></Field>
      <label className="flex h-9 items-center gap-1.5 px-1 text-xs text-zinc-600"><input disabled={connected} type="checkbox" checked={wsSkipTlsVerify} onChange={e => setWsSkipTlsVerify(e.target.checked)} />跳过 TLS 校验</label>
      {wsMode === 'shell' ? <><label className="flex h-9 items-center gap-1.5 px-1 text-xs text-zinc-600"><input type="checkbox" checked={wsLocalEcho} onChange={e => setWsLocalEcho(e.target.checked)} />本地回显</label><span className="flex h-9 items-center px-1 text-xs text-zinc-500">Shell 模式固定屏蔽心跳及响应</span></> : <label className="flex h-9 items-center gap-1.5 px-1 text-xs text-zinc-600"><input disabled={connected} type="checkbox" checked={showHeartbeat} onChange={e => setShowHeartbeat(e.target.checked)} />显示心跳及响应</label>}
      <button onClick={connected ? disconnect : () => void connect()} disabled={busy} className={primaryClass}>{connected ? '断开' : '连接'}</button>
      <ProxyFields state={proxyState} setters={proxySetters} disabled={connected} summary="启用代理（WS 经 CONNECT / SOCKS5 隧道）" />
    </div> : <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-start gap-2">
        <details open={connected ? paramsOpen : true} onToggle={e => connected && setParamsOpen(e.currentTarget.open)} className="min-w-0 flex-1 text-xs text-zinc-600">
          <summary className="cursor-pointer">SSH 连接参数</summary>
          <div className="mt-2 flex flex-wrap items-end gap-2">
            <Field label="主机"><input disabled={connected} value={host} onChange={e => setHost(e.target.value)} className={inputClass} /></Field>
            <Field label="端口"><input disabled={connected} type="number" min="1" max="65535" value={port} onChange={e => setPort(e.target.value)} className={`${inputClass} w-24`} /></Field>
            <Field label="用户名"><input disabled={connected} value={username} onChange={e => setUsername(e.target.value)} className={`${inputClass} w-28`} /></Field>
            <Field label="认证方式"><select disabled={connected} value={authMethod} onChange={e => setSavedAuthMethod(normalizeSshAuthMethod(e.target.value))} className={inputClass}><option value="password">密码</option><option value="privateKey">私钥</option><option value="agent">ssh-agent</option></select></Field>
            {authMethod === 'password' && <Field label="密码"><input disabled={connected} type="password" value={password} onChange={e => setPassword(e.target.value)} className={`${inputClass} w-36`} /></Field>}
            {authMethod === 'agent' && <span className="flex h-9 items-center px-1 text-xs text-zinc-500">使用本机 ssh-agent 中的密钥（Windows 为 OpenSSH Authentication Agent）</span>}
            {authMethod === 'privateKey' && <div className="flex basis-full flex-col gap-1">
              <div className="flex items-center gap-2 text-xs text-zinc-500">
                <span>私钥（PEM / OpenSSH）</span>
                <label className={`cursor-pointer rounded border border-zinc-300 bg-white px-2 py-0.5 text-xs text-zinc-700 hover:bg-zinc-50 ${connected ? 'pointer-events-none opacity-50' : ''}`}>
                  选择文件
                  <input type="file" disabled={connected} className="hidden" onChange={async e => {
                    const file = e.target.files?.[0]
                    e.target.value = ''
                    if (!file) return
                    try { setPrivateKey(await file.text()) } catch { setError('failed to read private key file') }
                  }} />
                </label>
                <span className="text-zinc-400">仅保留在当前页面内存，不保存</span>
              </div>
              <textarea disabled={connected} value={privateKey} onChange={e => setPrivateKey(e.target.value)} rows={3} spellCheck={false} placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" className="w-full rounded border border-zinc-300 bg-white px-2 py-1 font-mono text-xs outline-none focus:border-teal-700 disabled:bg-zinc-100" />
              <Field label="私钥口令（可选）"><input disabled={connected} type="password" value={privateKeyPassphrase} onChange={e => setPrivateKeyPassphrase(e.target.value)} className={`${inputClass} w-36`} /></Field>
            </div>}
            <Field label="手动指定指纹（可选，严格校验）"><input disabled={connected} value={hostKeyFingerprint} onChange={e => setHostKeyFingerprint(e.target.value)} placeholder="SHA256:…" className={`${inputClass} w-80`} /></Field>
            <Field label="自定义提示符结尾字符（可选）"><input disabled={connected} value={sshPromptSuffixes} onChange={e => setSshPromptSuffixes(e.target.value)} placeholder="如 : λ" className={`${inputClass} w-28`} /></Field>
            <ProxyFields state={proxyState} setters={proxySetters} disabled={connected} summary="启用代理（SSH 经 CONNECT / SOCKS5 隧道）" />
          </div>
        </details>
        <SshConnectionHistory
          records={connectionHistory}
          disabled={connected}
          onSelect={selectConnection}
          onUpdateNote={(id, note) => persistConnectionHistory(updateSshConnectionNote(connectionHistoryRef.current, id, note))}
          onDelete={(id) => persistConnectionHistory(deleteSshConnection(connectionHistoryRef.current, id))}
          onClear={() => persistConnectionHistory([])}
        />
        <button onClick={connected ? disconnect : () => void connect()} disabled={busy} className={primaryClass}>{connected ? '断开' : '连接 SSH'}</button>
      </div>
    </div>}

    {error && <div className="text-xs text-red-700">{error}</div>}
    {protocol === 'ssh' && notice && <div className="text-xs text-teal-700">{notice}</div>}
    {protocol === 'ssh' && hostKeyChallenge && <div className="rounded border border-red-300 bg-red-50 p-3 text-xs text-red-900">
      <div className="font-medium">SSH 主机指纹已变更，连接已停止</div>
      <div className="mt-1">目标：{target.label}</div>
      {hostKeyChallenge.expected && <div className="mt-1 break-all">此前信任：<code className="rounded bg-white px-1">{hostKeyChallenge.expected}</code></div>}
      <div className="mt-1 break-all">当前指纹：<code className="rounded bg-white px-1">{hostKeyChallenge.actual}</code></div>
      <div className="mt-1 text-red-800">若非服务器重装或管理员更换密钥，请警惕中间人攻击；请与服务器管理员核对新指纹后再继续。</div>
      <div className="mt-2 flex gap-2">
        <button onClick={() => setHostKeyChallenge(null)} className="h-8 rounded border border-red-300 bg-white px-3 text-xs font-medium text-red-800 hover:bg-red-100">取消</button>
        <button onClick={() => void connect(hostKeyChallenge.actual)} className="h-8 rounded bg-red-700 px-3 text-xs font-medium text-white hover:bg-red-800">我已核对，信任新指纹并连接</button>
      </div>
    </div>}
    <div className={protocol === 'ws' || protocol === 'ssh' ? 'flex min-h-0 flex-1 flex-col gap-3 lg:flex-row' : 'flex min-h-0 flex-1 flex-col'}>
    <div className={`flex min-h-0 flex-1 flex-col overflow-hidden border border-zinc-200 bg-white ${protocol === 'ws' || protocol === 'ssh' ? 'lg:min-w-0 lg:flex-[2]' : ''}`}>
      <div className="flex items-center justify-between border-b border-zinc-200 px-3 py-2 text-xs text-zinc-500"><span>{protocol === 'tcp' || protocol === 'udp' ? '探测结果' : connected ? '交互会话' : '会话输出'}</span><button onClick={clearStream} className="hover:text-zinc-800">清空</button></div>
      {/* 状态条贴在输出区顶部：被动断开时参数区会自动展开、内容变高，
          放底部会被推出首屏，用户就看不到断开原因了。 */}
      {(protocol === 'ssh' || protocol === 'ws') && <ConnectionStatus driver={protocol} />}
      {(protocol === 'ssh' || (protocol === 'ws' && wsMode === 'shell')) ? <Suspense fallback={<div className="min-h-0 flex-1 bg-zinc-950" />}><SshTerminal
        key={activeSessionId ?? 'terminal-idle'}
        ref={protocol === 'ssh' ? terminalRef : undefined}
        sessionId={activeSessionId ?? 'terminal-idle'}
        output={protocol === 'ssh' ? undefined : stream.filter(item => item.direction === 'in' && !item.heartbeat)}
        subscribe={protocol === 'ssh' ? subscribeSshOutput : undefined}
        interactive={Boolean(activeSessionId)}
        localEcho={protocol === 'ws' && wsMode === 'shell' && wsLocalEcho}
        onReady={(cols, rows) => activeSessionId && (protocol === 'ssh' || (protocol === 'ws' && wsMode === 'shell'))
          ? sendSession(activeSessionId, protocol === 'ssh' ? { type: 'resize', cols, rows } : { message: JSON.stringify({ type: 'resize', cols, rows }) })
          : Promise.resolve()}
        onInput={(data) => activeSessionId ? sendSession(activeSessionId, protocol === 'ssh' ? { input: data } : { message: data }) : Promise.resolve()}
        onCommand={protocol === 'ssh' ? recordCommand : undefined}
        customPromptSuffixes={protocol === 'ssh' ? sshPromptSuffixes : undefined}
        onResize={(cols, rows) => activeSessionId && protocol === 'ssh' ? sendSession(activeSessionId, { type: 'resize', cols, rows }) : Promise.resolve()}
        onError={(e) => setError(e instanceof Error ? e.message : String(e))}
      /></Suspense> : <div className="min-h-[160px] flex-1 overflow-auto bg-zinc-950 p-3 font-mono text-xs leading-5 text-zinc-100">
        {stream.map(item => <div key={item.id} className="whitespace-pre-wrap break-all"><span className="text-zinc-500">[{item.time}]</span>{' '}<span className={item.heartbeat ? 'text-amber-400' : item.direction === 'out' ? 'text-sky-300' : 'text-zinc-100'}>{item.text}</span></div>)}
        {stream.length === 0 && <span className="text-zinc-500">等待连接或探测</span>}<div ref={endRef} />
      </div>}
      {protocol === 'ws' && wsMode === 'message' && <div className="flex gap-2 border-t border-zinc-200 p-2"><label className="flex h-9 items-center gap-1.5 px-1 text-xs text-zinc-600"><input type="checkbox" checked={wsBinary} onChange={e => setWsBinary(e.target.checked)} />二进制</label><input value={input} onChange={e => setInput(e.target.value)} onKeyDown={e => e.key === 'Enter' && send()} disabled={!connected} placeholder={wsBinary ? '输入 Base64 内容…' : '发送消息…'} className="min-w-0 flex-1 rounded border border-zinc-300 px-2 py-1.5 font-mono text-sm disabled:bg-zinc-100" /><button onClick={send} disabled={!connected || !input} className={primaryClass}>发送</button></div>}
    </div>
    {protocol === 'ws' && <aside className="flex min-h-[180px] flex-1 flex-col overflow-hidden border border-zinc-200 bg-white lg:min-h-0 lg:w-[360px] lg:flex-none">
      <div className="flex items-center justify-between border-b border-zinc-200 px-3 py-2 text-xs text-zinc-600">
        <span>WebSocket 消息 ({wsFrames.length})</span>
        <button onClick={clearFrames} className="hover:text-zinc-900">清空</button>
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
    {protocol === 'ssh' && <SshCommandHistory
      records={sshHistory}
      connected={connected}
      currentTargetKey={target.key}
      runningCommandId={runningCommandId}
      onRun={runHistoryCommand}
      onDelete={removeCommands}
      onDeleteTarget={removeTarget}
    />}
    </div>
  </div>
}

const inputClass = 'h-9 rounded border border-zinc-300 bg-white px-2 text-sm outline-none focus:border-teal-700'
const primaryClass = 'h-9 rounded bg-teal-800 px-3 text-sm font-medium text-white hover:bg-teal-900 disabled:opacity-50'
function Field({ label, children }: { label: string; children: React.ReactNode }) { return <label className="flex flex-col gap-1 text-xs text-zinc-500">{label}{children}</label> }
