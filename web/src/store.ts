// Zustand 全局状态：连接状态、驱动列表、事件日志、HTTP 调试台。
import { create } from 'zustand'
import { rpc, type SessionEvent } from './lib/rpc'
import type { ProxyConfig } from './lib/proxy'

export interface LogEntry {
  id: number
  time: string
  kind: 'info' | 'event' | 'error'
  text: string
  detail?: string
}

export interface WsFrameEntry {
  id: number
  time: string
  direction: string
  text: string
  bytes: number
  binary: boolean
  heartbeat: boolean
  control: boolean
}

// 长连接被动断开的原因。驱动的 close 事件本身不带原因，这里汇总最近一次
// error 文本，供控制台在按钮复位时告诉用户「为什么断了」（如 EOF、ws close）。
export interface DisconnectNotice {
  driver: string
  reason: string
  time: string
}

// 链路中断但会话仍存活的状态（MQTT 开启自动重连时）：按钮保持「已连接」，
// 需要在状态条上提示「连接已中断，正在自动重连」，否则用户看不出中途断过。
export interface LinkDownNotice {
  driver: string
  time: string
}

export interface MqttMessageEntry {
  id: number
  time: string
  direction: 'in' | 'out' | 'none'
  topic?: string
  payload?: string
  qos?: number
  retain?: boolean
  action?: string
  connected?: boolean
  version?: string
}

interface AppState {
  status: 'connecting' | 'open' | 'closed'
  drivers: string[]
  version: string
  logs: LogEntry[]

  // HTTP 调试台
  httpSessionId: string | null
  // 当前 HTTP 会话使用的代理签名；代理变更时据此判定需重建会话。
  httpSessionProxyKey: string | null
  lastResponse: {
    status: number
    statusText: string
    headers: Record<string, string>
    body: string
    durationMs: number
  } | null
  sending: boolean
  activeDriver: string
  activeSessionId: string | null
  lastDisconnect: DisconnectNotice | null
  linkDown: LinkDownNotice | null
  stream: { id: number; direction: string; text: string; time: string; heartbeat?: boolean }[]
  wsFrames: WsFrameEntry[]
  mqttMessages: MqttMessageEntry[]

  init: () => () => void
  sendHttpRequest: (req: {
    method: string
    url: string
    headers: string
    body: string
    proxy?: ProxyConfig
  }) => Promise<void>
  clearLogs: () => void
  clearResponse: () => void
  setActiveDriver: (driver: string) => void
  createSession: (driver: string, config: unknown) => Promise<string>
  sendSession: (sessionId: string, data: unknown) => Promise<void>
  closeSession: (sessionId: string, preserveStream?: boolean) => Promise<void>
  clearStream: () => void
  clearWsFrames: () => void
  clearMqttMessages: () => void
}

let logId = 0
const MAX_LOGS = 500 // 事件日志上限，防止内存无限增长

const pushLog = (logs: LogEntry[], entry: Omit<LogEntry, 'id' | 'time'>): LogEntry[] =>
  [...logs, { ...entry, id: ++logId, time: new Date().toLocaleTimeString() }].slice(-MAX_LOGS)

// 代理配置的签名：未配置代理时返回 null，与「无代理」区分为两种状态。
const proxyKey = (p?: ProxyConfig): string | null => p ? JSON.stringify(p) : null

// SSH 终端输出直通车。vi/kubectl edit 等全屏 TUI 每秒产生数百个输出块，
// 若经过 React state 会把渲染吃满并被截断丢块（花屏 + 卡死）。
// SshTerminal 挂载时订阅，后端事件直接 terminal.write，不进 zustand。
const sshOutputListeners = new Set<(text: string) => void>()
export const subscribeSshOutput = (fn: (text: string) => void): (() => void) => {
  sshOutputListeners.add(fn)
  return () => { sshOutputListeners.delete(fn) }
}
const emitSshOutput = (text: string) => {
  ;(window as unknown as { __sshEv?: number }).__sshEv = ((window as unknown as { __sshEv?: number }).__sshEv ?? 0) + 1
  sshOutputListeners.forEach((fn) => fn(text))
}

// 运行时缓存清理器。localStorage 里的用户设置（含密码）按约定保留，不在此清理。
// 非 HTTP 会话的运行时状态。
type SessionRuntime = Pick<AppState, 'activeSessionId' | 'stream' | 'wsFrames' | 'mqttMessages'>
const clearSessionRuntime = (): SessionRuntime => ({ activeSessionId: null, stream: [], wsFrames: [], mqttMessages: [] })
// HTTP 会话的运行时状态（含代理签名与响应）。
type HttpRuntime = Pick<AppState, 'httpSessionId' | 'httpSessionProxyKey' | 'lastResponse'>
const clearHttpRuntime = (): HttpRuntime => ({ httpSessionId: null, httpSessionProxyKey: null, lastResponse: null })
// 探测会话（tcp/udp）关闭时保留 stream：其 close 事件不应清空刚收到的探测结果。
let preservedCloseSessionId: string | null = null
// 用户主动点「断开」的会话：close 事件先于 RPC 响应抵达，此时 activeSessionId 已
// 被事件处理器清空，事后无法靠它判断「是不是用户自己断的」。打标记跳过断开说明，
// 否则会把上一次被动断连残留的 error 文本套在这次主动断开上。
let userClosedSessionId: string | null = null
// 每个会话最近一次 error 文本：驱动上报的 close 不带原因，用它给状态条提供
// 「为什么断开」的说明（如 EOF、websocket close）。
const lastErrorText = new Map<string, string>()

export const useApp = create<AppState>((set, get) => ({
  status: 'connecting',
  drivers: [],
  version: '',
  logs: [],
  httpSessionId: null,
  httpSessionProxyKey: null,
  lastResponse: null,
  sending: false,
  activeDriver: 'http',
  activeSessionId: null,
  lastDisconnect: null,
  linkDown: null,
  stream: [],
  wsFrames: [],
  mqttMessages: [],

  init: () => {
    rpc.connect()

    const stopStatusListener = rpc.onStatus((status) => {
      if (status === 'closed') set({ status, ...clearSessionRuntime(), ...clearHttpRuntime(), lastDisconnect: null, linkDown: null })
      else set({ status })
    })

    const stopEventListener = rpc.onEvent((e: SessionEvent) => {
      const { httpSessionId, activeSessionId } = get()
      if (e.driver !== 'http' && e.type === 'error') {
        const msg = (e.data as { message?: string })?.message
        if (msg) lastErrorText.set(e.sessionId, msg)
      }
      if (e.driver === 'http') {
        if (e.type === 'message') {
          set({ lastResponse: e.data as AppState['lastResponse'] })
          set((s) => ({
            logs: pushLog(s.logs, {
              kind: 'event',
              text: 'HTTP 响应',
              detail: JSON.stringify(e.data),
            }),
          }))
        } else if (e.type === 'error') {
          const msg = (e.data as { message?: string })?.message ?? 'unknown error'
          set((s) => ({ logs: pushLog(s.logs, { kind: 'error', text: `http 错误: ${msg}` }) }))
        }
      }
      if (e.type === 'open' && e.driver !== 'http') {
        if (e.driver === get().activeDriver && !get().activeSessionId) {
          set({ activeSessionId: e.sessionId, lastDisconnect: null, linkDown: null })
        }
        set((s) => ({ logs: pushLog(s.logs, { kind: 'info', text: `${e.driver.toUpperCase()} 连接已建立` }) }))
      }
      if (e.type === 'close') {
        const userClosed = e.sessionId === userClosedSessionId
        if (userClosed) userClosedSessionId = null
        set((s) => ({ logs: pushLog(s.logs, { kind: 'info', text: `${e.driver.toUpperCase()} 连接已关闭` }) }))
        const reason = lastErrorText.get(e.sessionId) ?? ''
        lastErrorText.delete(e.sessionId)
        if (e.sessionId === httpSessionId) set(clearHttpRuntime())
        if (e.sessionId === get().activeSessionId && e.sessionId !== preservedCloseSessionId && !userClosed) {
          // 保留一个断开说明：按钮已经复位，但用户需要知道会话为什么没了。
          const time = new Date(e.time).toLocaleTimeString()
          const notice = { driver: e.driver, reason, time }
          if (e.driver === 'mqtt') {
            // MQTT 的消息面板是排查断连的主要线索：断连时清空会让面板瞬间归零，
            // 看起来像「什么都没发生」。保留历史消息并追加一条系统消息。
            set((s) => ({
              ...clearSessionRuntime(),
              mqttMessages: [...s.mqttMessages, {
                id: ++logId,
                direction: 'none' as const,
                payload: `连接已断开${reason ? `：${reason}` : ''}`,
                time,
              }].slice(-1000),
              lastDisconnect: notice,
              linkDown: null,
            }))
          } else {
            set({ ...clearSessionRuntime(), lastDisconnect: notice })
          }
        }
      }
      // MQTT 错误（被动断线、自动重连中的连接失败）以系统消息落到消息面板：
      // 开启自动重连时会话仍然存活，用户需要知道当前连接不可用。
      if (e.sessionId === activeSessionId && e.driver === 'mqtt' && e.type === 'error') {
        const message = (e.data as { message?: string })?.message ?? 'unknown error'
        set((s) => ({ mqttMessages: [...s.mqttMessages, {
          id: ++logId,
          direction: 'none' as const,
          payload: message,
          time: new Date(e.time).toLocaleTimeString(),
        }].slice(-1000) }))
      }
      if (e.sessionId === activeSessionId && e.driver === 'mqtt' && e.type === 'message') {
        const d = (e.data ?? {}) as Omit<MqttMessageEntry, 'id' | 'time' | 'direction'> & { linkState?: string }
        // 链路状态事件：会话没断（自动重连中），只是底层连接掉了，不能当消息渲染。
        if (d.linkState) {
          const time = new Date(e.time).toLocaleTimeString()
          const down = d.linkState === 'down'
          // 断开时驱动已先上报 error（EOF / connection lost），消息面板里已有原因，
          // 这里只更新状态条，避免两条「系统」消息说同一件事；恢复时才补一条。
          if (down) {
            set({ linkDown: { driver: 'mqtt', time } })
          } else {
            // 已重连成功，上一次的错误文本不再代表当前连接，避免后续真正断开时
            // 把旧原因当成这次的原因。
            lastErrorText.delete(e.sessionId)
            set((s) => ({
              linkDown: null,
              mqttMessages: [...s.mqttMessages, {
                id: ++logId,
                direction: 'none' as const,
                payload: '连接已恢复',
                time,
              }].slice(-1000),
            }))
          }
          return
        }
        set((s) => ({ mqttMessages: [...s.mqttMessages, {
          ...d,
          id: ++logId,
          direction: (e.direction ?? 'none') as MqttMessageEntry['direction'],
          time: new Date(e.time).toLocaleTimeString(),
        }].slice(-1000) }))
      }
      // SSH 终端输出走直通车，不进 stream（避免高频 setState 与 1000 条截断）。
      if (e.sessionId === activeSessionId && e.driver === 'ssh') {
        const d = (e.data ?? {}) as { text?: string; message?: string }
        const text = d.text ?? d.message ?? (e.type === 'open' ? '会话已建立' : '')
        if (text && e.type !== 'close') emitSshOutput(text)
      }
      if (e.sessionId === activeSessionId && (e.driver === 'ws' || e.driver === 'tcp' || e.driver === 'udp')) {
        const d = (e.data ?? {}) as { text?: string; message?: string; payload?: string; base64?: string; bytes?: number; binary?: boolean; heartbeat?: boolean; control?: boolean; status?: string }
        if (e.driver === 'ws' && e.type === 'frame') {
          const text = d.binary ? `base64: ${d.base64 ?? ''}` : d.message ?? ''
          set((s) => ({
            wsFrames: [...s.wsFrames, {
              id: ++logId,
              direction: e.direction ?? 'none',
              text,
              time: new Date(e.time).toLocaleTimeString(),
              bytes: d.bytes ?? new TextEncoder().encode(text).length,
              binary: Boolean(d.binary),
              heartbeat: Boolean(d.heartbeat),
              control: Boolean(d.control),
            }].slice(-1000),
          }))
        }
        const text = d.text ?? d.message ?? d.payload ?? (e.type === 'open' ? '会话已建立' : '')
        if (e.type !== 'frame' && text) set((s) => ({ stream: [...s.stream, { id: ++logId, direction: e.direction ?? 'none', text, time: new Date(e.time).toLocaleTimeString(), heartbeat: d.heartbeat }].slice(-1000) }))
      }
    })

    // 连接就绪后拉取服务信息
    const pollInfo = async () => {
      if (get().version) return
      try {
        const info = await rpc.call<{ version: string; drivers: string[] }>('info')
        set({ version: info.version, drivers: info.drivers })
      } catch {
        /* ws 未就绪，重连后由 status 监听重试 */
      }
    }
    pollInfo()
    const stopInfoListener = rpc.onStatus((status) => {
      if (status === 'open') pollInfo()
    })

    return () => {
      stopStatusListener()
      stopEventListener()
      stopInfoListener()
    }
  },

  sendHttpRequest: async (req) => {
    set({ sending: true })
    try {
      let headers: Record<string, string> = {}
      if (req.headers.trim()) {
        for (const line of req.headers.split('\n')) {
          const idx = line.indexOf(':')
          if (idx > 0) headers[line.slice(0, idx).trim()] = line.slice(idx + 1).trim()
        }
      }
      set((s) => ({
        logs: pushLog(s.logs, {
          kind: 'info',
          text: `${req.method.toUpperCase()} ${req.url}`,
        }),
      }))
      const data = { method: req.method, url: req.url, headers, body: req.body || undefined }
      const key = proxyKey(req.proxy)
      const createHttpSession = async () => {
        const config = req.proxy ? { proxy: req.proxy } : {}
        const r = await rpc.call<{ sessionId: string }>('session.create', { driver: 'http', config })
        set({ httpSessionId: r.sessionId, httpSessionProxyKey: key })
        return r.sessionId
      }
      let sid = get().httpSessionId
      // 代理配置变更（含「从有代理改为无代理」）时，旧会话的 Transport/Tunnel 已固化，必须重建。
      if (sid && get().httpSessionProxyKey !== key) {
        try { await rpc.call('session.close', { sessionId: sid }) } catch { /* 会话可能已失效 */ }
        set(clearHttpRuntime())
        sid = null
      }
      if (!sid) sid = await createHttpSession()
      try {
        await rpc.call('session.send', { sessionId: sid, data })
      } catch (err) {
        if (!(err instanceof Error) || !/session not found/.test(err.message)) throw err
        // session not found：重建会话，重试必须带同一份代理配置。
        set(clearHttpRuntime())
        sid = await createHttpSession()
        await rpc.call('session.send', { sessionId: sid, data })
      }
    } catch (err) {
      set((s) => ({
        logs: pushLog(s.logs, {
          kind: 'error',
          text: `发送失败: ${err instanceof Error ? err.message : String(err)}`,
        }),
      }))
    } finally {
      set({ sending: false })
    }
  },

  clearLogs: () => set({ logs: [] }),
  clearResponse: () => set({ lastResponse: null }),
  setActiveDriver: (activeDriver) => {
    const sessionId = get().activeSessionId
    const httpSessionId = get().httpSessionId
    // 切换驱动：两个会话槽位都要关闭并清理，避免 HTTP 代理隧道在后端残留。
    set({ activeDriver, ...clearSessionRuntime(), ...clearHttpRuntime(), lastDisconnect: null, linkDown: null })
    if (sessionId) void rpc.call('session.close', { sessionId }).catch((err) => {
      set((s) => ({ logs: pushLog(s.logs, { kind: 'error', text: `关闭会话失败: ${err instanceof Error ? err.message : String(err)}` }) }))
    })
    if (httpSessionId) void rpc.call('session.close', { sessionId: httpSessionId }).catch(() => { /* 会话可能已失效 */ })
  },
  createSession: async (driver, config) => {
    const oldSessionId = get().activeSessionId
    set({ ...clearSessionRuntime(), lastDisconnect: null, linkDown: null })
    if (oldSessionId) {
      try { await rpc.call('session.close', { sessionId: oldSessionId }) }
      catch (err) { set((s) => ({ logs: pushLog(s.logs, { kind: 'error', text: `关闭旧会话失败: ${err instanceof Error ? err.message : String(err)}` }) })) }
    }
    const r = await rpc.call<{ sessionId: string }>('session.create', { driver, config })
    set({ activeSessionId: r.sessionId })
    return r.sessionId
  },
  sendSession: async (sessionId, data) => { await rpc.call('session.send', { sessionId, data }) },
  closeSession: async (sessionId, preserveStream = false) => {
    // close 事件在 RPC 响应前推送，先打标记让事件处理器跳过 stream 清理与断开说明。
    if (preserveStream) preservedCloseSessionId = sessionId
    userClosedSessionId = sessionId
    try {
      await rpc.call('session.close', { sessionId })
    } catch (err) {
      if (!(err instanceof Error) || !err.message.includes('session not found')) throw err
    } finally {
      if (preserveStream) preservedCloseSessionId = null
    }
    // 主动断开：会话归属的运行时状态一并清理，避免下次连接看到上一次的数据。
    // 主动断开不留下断开说明（用户自己点的，按钮就在手边）。
    // 探测（tcp/udp）保留 stream，只清会话引用。
    // close 事件可能已先把 activeSessionId 清空，故 null 也视为「仍是本会话」。
    const active = get().activeSessionId
    if (active === sessionId || active === null) {
      set(preserveStream
        ? { activeSessionId: null, lastDisconnect: null, linkDown: null }
        : { ...clearSessionRuntime(), lastDisconnect: null, linkDown: null })
    }
    if (get().httpSessionId === sessionId) set(clearHttpRuntime())
  },
  clearStream: () => set({ stream: [] }),
  clearWsFrames: () => set({ wsFrames: [] }),
  clearMqttMessages: () => set({ mqttMessages: [] }),
}))
