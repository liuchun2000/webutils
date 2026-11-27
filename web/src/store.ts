// Zustand 全局状态：连接状态、驱动列表、事件日志、HTTP 调试台。
import { create } from 'zustand'
import { rpc, type SessionEvent } from './lib/rpc'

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
  stream: { id: number; direction: string; text: string; time: string; heartbeat?: boolean }[]
  wsFrames: WsFrameEntry[]
  mqttMessages: MqttMessageEntry[]

  init: () => () => void
  sendHttpRequest: (req: {
    method: string
    url: string
    headers: string
    body: string
  }) => Promise<void>
  clearLogs: () => void
  clearResponse: () => void
  setActiveDriver: (driver: string) => void
  createSession: (driver: string, config: unknown) => Promise<string>
  sendSession: (sessionId: string, data: unknown) => Promise<void>
  closeSession: (sessionId: string) => Promise<void>
  clearStream: () => void
  clearWsFrames: () => void
  clearMqttMessages: () => void
}

let logId = 0
const MAX_LOGS = 500 // 事件日志上限，防止内存无限增长

const pushLog = (logs: LogEntry[], entry: Omit<LogEntry, 'id' | 'time'>): LogEntry[] =>
  [...logs, { ...entry, id: ++logId, time: new Date().toLocaleTimeString() }].slice(-MAX_LOGS)

export const useApp = create<AppState>((set, get) => ({
  status: 'connecting',
  drivers: [],
  version: '',
  logs: [],
  httpSessionId: null,
  lastResponse: null,
  sending: false,
  activeDriver: 'http',
  activeSessionId: null,
  stream: [],
  wsFrames: [],
  mqttMessages: [],

  init: () => {
    rpc.connect()

    const stopStatusListener = rpc.onStatus((status) => {
      if (status === 'closed') set({ status, httpSessionId: null, activeSessionId: null, stream: [], wsFrames: [], mqttMessages: [] })
      else set({ status })
    })

    const stopEventListener = rpc.onEvent((e: SessionEvent) => {
      const { httpSessionId, activeSessionId } = get()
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
          set({ activeSessionId: e.sessionId })
        }
        set((s) => ({ logs: pushLog(s.logs, { kind: 'info', text: `${e.driver.toUpperCase()} 连接已建立` }) }))
      }
      if (e.type === 'close') {
        set((s) => ({ logs: pushLog(s.logs, { kind: 'info', text: `${e.driver.toUpperCase()} 连接已关闭` }) }))
        if (e.sessionId === httpSessionId) set({ httpSessionId: null })
        if (e.sessionId === get().activeSessionId) set({ activeSessionId: null })
      }
      if (e.sessionId === activeSessionId && e.driver === 'mqtt' && e.type === 'message') {
        const d = (e.data ?? {}) as Omit<MqttMessageEntry, 'id' | 'time' | 'direction'>
        set((s) => ({ mqttMessages: [...s.mqttMessages, {
          ...d,
          id: ++logId,
          direction: (e.direction ?? 'none') as MqttMessageEntry['direction'],
          time: new Date(e.time).toLocaleTimeString(),
        }].slice(-1000) }))
      }
      if (e.sessionId === activeSessionId && (e.driver === 'ssh' || e.driver === 'ws' || e.driver === 'tcp' || e.driver === 'udp')) {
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
      const createHttpSession = async () => {
        const r = await rpc.call<{ sessionId: string }>('session.create', { driver: 'http', config: {} })
        set({ httpSessionId: r.sessionId })
        return r.sessionId
      }
      let sid = get().httpSessionId
      if (!sid) sid = await createHttpSession()
      try {
        await rpc.call('session.send', { sessionId: sid, data })
      } catch (err) {
        if (!(err instanceof Error) || !/session not found/.test(err.message)) throw err
        set({ httpSessionId: null })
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
    set({ activeDriver, activeSessionId: null, stream: [], wsFrames: [], mqttMessages: [] })
    if (sessionId) void rpc.call('session.close', { sessionId }).catch((err) => {
      set((s) => ({ logs: pushLog(s.logs, { kind: 'error', text: `关闭会话失败: ${err instanceof Error ? err.message : String(err)}` }) }))
    })
  },
  createSession: async (driver, config) => {
    const oldSessionId = get().activeSessionId
    set({ activeSessionId: null, stream: [], wsFrames: [], mqttMessages: [] })
    if (oldSessionId) {
      try { await rpc.call('session.close', { sessionId: oldSessionId }) }
      catch (err) { set((s) => ({ logs: pushLog(s.logs, { kind: 'error', text: `关闭旧会话失败: ${err instanceof Error ? err.message : String(err)}` }) })) }
    }
    const r = await rpc.call<{ sessionId: string }>('session.create', { driver, config })
    set({ activeSessionId: r.sessionId })
    return r.sessionId
  },
  sendSession: async (sessionId, data) => { await rpc.call('session.send', { sessionId, data }) },
  closeSession: async (sessionId) => {
    try {
      await rpc.call('session.close', { sessionId })
    } catch (err) {
      if (!(err instanceof Error) || !err.message.includes('session not found')) throw err
    }
    if (get().activeSessionId === sessionId) set({ activeSessionId: null })
  },
  clearStream: () => set({ stream: [] }),
  clearWsFrames: () => set({ wsFrames: [] }),
  clearMqttMessages: () => set({ mqttMessages: [] }),
}))
