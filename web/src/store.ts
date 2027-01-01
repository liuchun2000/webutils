// Zustand 全局状态：连接状态、驱动列表、事件日志、HTTP 调试台。
import { create } from 'zustand'
import { rpc } from './lib/rpc'
import type { ProxyConfig } from './lib/proxy'
import {
  clearHttpRuntime,
  clearSessionRuntime,
  createEventContext,
  reduceSessionEvent,
  type DisconnectNotice,
  type EventSlice,
  type FrameEntry,
  type HttpHistoryEntry,
  type LinkDownNotice,
  type LogEntry,
  type MqttMessageEntry,
} from './lib/eventReducer'
import { DRIVER_HANDLERS } from './drivers/registry'
import { parseHeaderLines } from './lib/headerLines'
import type { MultipartFieldPayload } from './lib/httpMultipart'

export type { DisconnectNotice, FrameEntry, HttpHistoryEntry, LinkDownNotice, LogEntry, MqttMessageEntry }

interface AppState extends EventSlice {
  status: 'connecting' | 'open' | 'closed'
  drivers: string[]
  version: string
  sending: boolean

  init: () => () => void
  sendHttpRequest: (req: {
    method: string
    url: string
    headers: string
    body: string
    multipart?: MultipartFieldPayload[]
    timeoutMs?: number
    followRedirects?: boolean
    skipTlsVerify?: boolean
    stream?: boolean
    proxy?: ProxyConfig
  }) => Promise<void>
  cancelHttpRequest: () => Promise<void>
  clearLogs: () => void
  clearResponse: () => void
  selectHttpResponse: (id: number) => void
  setActiveDriver: (driver: string) => void
  createSession: (driver: string, config: unknown) => Promise<string>
  sendSession: (sessionId: string, data: unknown) => Promise<void>
  closeSession: (sessionId: string, preserveStream?: boolean) => Promise<void>
  clearStream: () => void
  clearFrames: () => void
  clearMqttMessages: () => void
}

let logId = 0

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

const eventCtx = createEventContext({ nextId: () => ++logId, emitSshOutput })
const pushLog = eventCtx.pushLog

// HTTP 会话配置签名：代理或重定向 / TLS 选项变化时都要重建会话，
// 这些选项在 session.create 阶段固化为 Client/Transport 配置。
const httpSessionConfig = (req: {
  proxy?: ProxyConfig
  followRedirects?: boolean
  skipTlsVerify?: boolean
}): { key: string; config: Record<string, unknown> } => {
  const config: Record<string, unknown> = {}
  if (req.proxy) config.proxy = req.proxy
  if (req.followRedirects) config.followRedirects = true
  if (req.skipTlsVerify) config.skipTlsVerify = true
  return {
    config,
    key: JSON.stringify({
      proxy: req.proxy ?? null,
      followRedirects: Boolean(req.followRedirects),
      skipTlsVerify: Boolean(req.skipTlsVerify),
    }),
  }
}

export const useApp = create<AppState>((set, get) => ({
  status: 'connecting',
  drivers: [],
  version: '',
  logs: [],
  httpSessionId: null,
  httpSessionProxyKey: null,
  lastResponse: null,
  httpStreaming: null,
  httpHistory: [],
  httpPendingRequest: null,
  httpSelectedId: null,
  sending: false,
  activeDriver: 'http',
  activeSessionId: null,
  lastDisconnect: null,
  linkDown: null,
  stream: [],
  frames: [],
  mqttMessages: [],

  init: () => {
    rpc.connect()

    const stopStatusListener = rpc.onStatus((status) => {
      if (status === 'closed') set({ status, ...clearSessionRuntime(), ...clearHttpRuntime(), lastDisconnect: null, linkDown: null })
      else set({ status })
    })

    const stopEventListener = rpc.onEvent((e) => {
      set(reduceSessionEvent(get(), e, eventCtx, DRIVER_HANDLERS))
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
    if (get().sending) return // 同一时刻只允许一个 HTTP 请求，避免 lastResponse 被并发覆盖
    set({ sending: true })
    try {
      const headers = parseHeaderLines(req.headers)
      set((s) => ({
        logs: pushLog(s.logs, {
          kind: 'info',
          text: `${req.method.toUpperCase()} ${req.url}`,
        }),
      }))
      const data: Record<string, unknown> = { method: req.method, url: req.url, headers }
      // multipart 模式下由字段数组生成请求体，不再发送原始 body。
      if (req.multipart && req.multipart.length > 0) data.multipart = req.multipart
      else data.body = req.body || undefined
      if (req.timeoutMs && req.timeoutMs > 0) data.timeoutMs = req.timeoutMs
      if (req.stream) data.stream = true
      const { key, config } = httpSessionConfig(req)
      const createHttpSession = async () => {
        const r = await rpc.call<{ sessionId: string }>('session.create', { driver: 'http', config })
        set({ httpSessionId: r.sessionId, httpSessionProxyKey: key })
        return r.sessionId
      }
      let sid = get().httpSessionId
      // 会话配置变更（代理、重定向、TLS 选项）时，旧会话的 Client/Transport 已固化，必须重建。
      if (sid && get().httpSessionProxyKey !== key) {
        try { await rpc.call('session.close', { sessionId: sid }) } catch { /* 会话可能已失效 */ }
        set(clearHttpRuntime())
        sid = null
      }
      if (!sid) sid = await createHttpSession()
      const pending = { method: req.method.toUpperCase(), url: req.url }
      // 每次 send 前登记当前请求信息，驱动回推响应事件时据此生成历史条目。
      const sendOnce = async (sessionId: string) => {
        set({ httpPendingRequest: pending })
        await rpc.call('session.send', { sessionId, data })
      }
      try {
        await sendOnce(sid)
      } catch (err) {
        if (!(err instanceof Error) || !/session not found/.test(err.message)) throw err
        // session not found：重建会话，重试必须带同一份会话配置。
        set(clearHttpRuntime())
        sid = await createHttpSession()
        await sendOnce(sid)
      }
    } catch (err) {
      set((s) => ({
        httpPendingRequest: null,
        httpStreaming: null,
        logs: pushLog(s.logs, {
          kind: 'error',
          text: `send failed: ${err instanceof Error ? err.message : String(err)}`,
        }),
      }))
    } finally {
      set({ sending: false })
    }
  },

  // 取消进行中的 HTTP 请求：关闭其会话会取消驱动侧请求 ctx。
  cancelHttpRequest: async () => {
    const sid = get().httpSessionId
    if (!sid) return
    try { await rpc.call('session.close', { sessionId: sid }) } catch { /* 会话可能已失效 */ }
    set(clearHttpRuntime())
  },

  clearLogs: () => set({ logs: [] }),
  clearResponse: () => set({ lastResponse: null, httpHistory: [], httpSelectedId: null }),
  selectHttpResponse: (id) => {
    const entry = get().httpHistory.find((item) => item.id === id)
    if (!entry) return
    set({ lastResponse: entry.response, httpSelectedId: id })
  },
  setActiveDriver: (activeDriver) => {
    const sessionId = get().activeSessionId
    const httpSessionId = get().httpSessionId
    // 切换驱动：两个会话槽位都要关闭并清理，避免 HTTP 代理隧道在后端残留。
    set({ activeDriver, ...clearSessionRuntime(), ...clearHttpRuntime(), lastDisconnect: null, linkDown: null })
    if (sessionId) void rpc.call('session.close', { sessionId }).catch((err) => {
      set((s) => ({ logs: pushLog(s.logs, { kind: 'error', text: `close session failed: ${err instanceof Error ? err.message : String(err)}` }) }))
    })
    if (httpSessionId) void rpc.call('session.close', { sessionId: httpSessionId }).catch(() => { /* 会话可能已失效 */ })
  },
  createSession: async (driver, config) => {
    const oldSessionId = get().activeSessionId
    set({ ...clearSessionRuntime(), lastDisconnect: null, linkDown: null })
    if (oldSessionId) {
      try { await rpc.call('session.close', { sessionId: oldSessionId }) }
      catch (err) { set((s) => ({ logs: pushLog(s.logs, { kind: 'error', text: `close previous session failed: ${err instanceof Error ? err.message : String(err)}` }) })) }
    }
    const r = await rpc.call<{ sessionId: string }>('session.create', { driver, config })
    set({ activeSessionId: r.sessionId })
    return r.sessionId
  },
  sendSession: async (sessionId, data) => { await rpc.call('session.send', { sessionId, data }) },
  closeSession: async (sessionId, preserveStream = false) => {
    // close 事件在 RPC 响应前推送，先打标记让事件处理器跳过 stream 清理与断开说明。
    if (preserveStream) eventCtx.preservedCloseSessionId = sessionId
    eventCtx.userClosedSessionId = sessionId
    try {
      await rpc.call('session.close', { sessionId })
    } catch (err) {
      if (!(err instanceof Error) || !err.message.includes('session not found')) throw err
    } finally {
      if (preserveStream) eventCtx.preservedCloseSessionId = null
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
  clearFrames: () => set({ frames: [] }),
  clearMqttMessages: () => set({ mqttMessages: [] }),
}))
