// 会话事件归约器：把 WS 推送的事件转换为页面状态。
// 状态转换集中在此，store.ts 只负责订阅 RPC 与写入 zustand；
// 各协议的专属归约逻辑由 drivers/registry.ts 按驱动名注册。
import type { SessionEvent } from './rpc'

export interface LogEntry {
  id: number
  time: string
  kind: 'info' | 'event' | 'error'
  text: string
  detail?: string
}

export interface FrameEntry {
  id: number
  sessionId: string
  time: string
  direction: string
  text: string
  bytes: number
  binary: boolean
  heartbeat: boolean
  control: boolean
}

export interface DisconnectNotice {
  driver: string
  reason: string
  time: string
}

export interface LinkDownNotice {
  driver: string
  time: string
}

export interface MqttUserProperty {
  key: string
  value: string
}

export interface MqttMessageEntry {
  id: number
  time: string
  direction: 'in' | 'out' | 'none'
  topic?: string
  payload?: string
  // 二进制载荷不走 payload，改由 base64 无损回传；bytes 为原始字节数。
  binary?: boolean
  base64?: string
  bytes?: number
  // MQTT 5.0 消息属性（contentType、responseTopic、userProperties 等）。
  properties?: Record<string, unknown>
  qos?: number
  retain?: boolean
  action?: string
  connected?: boolean
  version?: string
}

export interface StreamEntry {
  id: number
  direction: string
  text: string
  time: string
  heartbeat?: boolean
}

export interface HttpResponseData {
  status: number
  statusText: string
  headers: Record<string, string[]>
  body: string
  // 二进制响应由后端以 Base64 传输，body 为空；bodyBase64 解码后即原始字节。
  bodyBase64?: string
  binary?: boolean
  sizeBytes?: number
  durationMs: number
  finalUrl?: string
  truncated?: boolean
  readError?: string
}

// 已发出的 HTTP 请求信息：响应事件到达时用于拼装历史条目。
export interface HttpPendingRequest {
  method: string
  url: string
}

export interface HttpHistoryEntry {
  id: number
  time: string
  method: string
  url: string
  response: HttpResponseData
}

// 事件处理涉及的 zustand 状态切片，与具体事件源解耦，便于单测。
export interface EventSlice {
  logs: LogEntry[]
  activeDriver: string
  activeSessionId: string | null
  httpSessionId: string | null
  httpSessionProxyKey: string | null
  lastResponse: HttpResponseData | null
  httpHistory: HttpHistoryEntry[]
  httpPendingRequest: HttpPendingRequest | null
  httpSelectedId: number | null
  lastDisconnect: DisconnectNotice | null
  linkDown: LinkDownNotice | null
  stream: StreamEntry[]
  frames: FrameEntry[]
  mqttMessages: MqttMessageEntry[]
}

export interface EventContext {
  // 记录每个会话最近一次错误文本，供 close 事件补充断开原因。
  lastErrorText: Map<string, string>
  // 用户主动断开的会话：close 事件先于 RPC 响应抵达，需要跳过断开说明。
  userClosedSessionId: string | null
  // 探测会话关闭时保留 stream，避免清空刚收到的探测结果。
  preservedCloseSessionId: string | null
  nextId: () => number
  pushLog: (logs: LogEntry[], entry: Omit<LogEntry, 'id' | 'time'>) => LogEntry[]
  emitSshOutput: (text: string) => void
  timeString: (date?: Date) => string
}

export function createEventContext(opts: {
  nextId: () => number
  emitSshOutput: (text: string) => void
}): EventContext {
  return {
    lastErrorText: new Map(),
    userClosedSessionId: null,
    preservedCloseSessionId: null,
    nextId: opts.nextId,
    pushLog: (logs, entry) => [...logs, {
      ...entry,
      id: opts.nextId(),
      time: new Date().toLocaleTimeString(),
    }].slice(-MAX_LOGS),
    emitSshOutput: opts.emitSshOutput,
    timeString: (date) => (date ?? new Date()).toLocaleTimeString(),
  }
}

export const MAX_LOGS = 500
export const MAX_MESSAGES = 1000
export const MAX_HTTP_HISTORY = 50
// 历史响应保留的总内容上限（按文本长度 / Base64 长度估算），避免多次大响应
// 堆在浏览器内存里；超过时丢最旧的条目，但始终保留最新一条。
export const MAX_HTTP_HISTORY_CHARS = 16 * 1024 * 1024

function historyEntryChars(entry: HttpHistoryEntry): number {
  const response = entry.response
  return response.bodyBase64 ? response.bodyBase64.length : (response.body?.length ?? 0)
}

export function emptyEventSlice(): EventSlice {
  return {
    logs: [],
    activeDriver: 'http',
    activeSessionId: null,
    httpSessionId: null,
    httpSessionProxyKey: null,
    lastResponse: null,
    httpHistory: [],
    httpPendingRequest: null,
    httpSelectedId: null,
    lastDisconnect: null,
    linkDown: null,
    stream: [],
    frames: [],
    mqttMessages: [],
  }
}

export function clearSessionRuntime(): Pick<EventSlice, 'activeSessionId' | 'stream' | 'frames' | 'mqttMessages'> {
  return { activeSessionId: null, stream: [], frames: [], mqttMessages: [] }
}

export function clearHttpRuntime(): Pick<
  EventSlice,
  'httpSessionId' | 'httpSessionProxyKey' | 'lastResponse' | 'httpHistory' | 'httpPendingRequest' | 'httpSelectedId'
> {
  return {
    httpSessionId: null,
    httpSessionProxyKey: null,
    lastResponse: null,
    httpHistory: [],
    httpPendingRequest: null,
    httpSelectedId: null,
  }
}

export interface DriverEventHandlers {
  onEvent?: (slice: EventSlice, e: SessionEvent, ctx: EventContext) => EventSlice
  // 被动断开时传入清理前的状态，驱动可返回需要保留的状态补丁（如 MQTT 历史消息）。
  onClose?: (slice: EventSlice, e: SessionEvent, ctx: EventContext, reason: string) => Partial<EventSlice>
}

// reduceSessionEvent 先执行所有驱动共享的 open / close 语义，再分派给驱动专属归约器。
export function reduceSessionEvent(
  state: EventSlice,
  e: SessionEvent,
  ctx: EventContext,
  handlers: Record<string, DriverEventHandlers>,
): EventSlice {
  let s = state

  if (e.driver !== 'http' && e.type === 'error') {
    const msg = (e.data as { message?: string })?.message
    if (msg) ctx.lastErrorText.set(e.sessionId, msg)
  }

  if (e.type === 'open' && e.driver !== 'http') {
    if (e.driver === s.activeDriver && !s.activeSessionId) {
      s = { ...s, activeSessionId: e.sessionId, lastDisconnect: null, linkDown: null }
    }
    s = { ...s, logs: ctx.pushLog(s.logs, { kind: 'info', text: `${e.driver.toUpperCase()} 连接已建立` }) }
  }

  if (e.type === 'close') {
    const userClosed = e.sessionId === ctx.userClosedSessionId
    if (userClosed) ctx.userClosedSessionId = null
    s = { ...s, logs: ctx.pushLog(s.logs, { kind: 'info', text: `${e.driver.toUpperCase()} 连接已关闭` }) }
    const reason = ctx.lastErrorText.get(e.sessionId) ?? ''
    ctx.lastErrorText.delete(e.sessionId)
    if (e.sessionId === s.httpSessionId) s = { ...s, ...clearHttpRuntime() }
    if (e.sessionId === s.activeSessionId && e.sessionId !== ctx.preservedCloseSessionId && !userClosed) {
      const notice: DisconnectNotice = { driver: e.driver, reason, time: ctx.timeString(new Date(e.time)) }
      const beforeClear = s
      s = { ...s, ...clearSessionRuntime(), lastDisconnect: notice, linkDown: null }
      const onClose = handlers[e.driver]?.onClose
      if (onClose) s = { ...s, ...onClose(beforeClear, e, ctx, reason) }
    }
    return s
  }

  return handlers[e.driver]?.onEvent?.(s, e, ctx) ?? s
}

export const reduceHttpEvent: DriverEventHandlers = {
  onEvent: (s, e, ctx) => {
    // 只接收当前 HTTP 会话的事件：取消、重建会话或断线后旧会话迟到的响应
    // 不能覆盖现有响应/历史，也不能让已取消的请求重新填回面板。
    if (e.sessionId !== s.httpSessionId) return s
    if (e.type === 'message') {
      const response = e.data as HttpResponseData
      const pending = s.httpPendingRequest
      const entry: HttpHistoryEntry = {
        id: ctx.nextId(),
        time: ctx.timeString(new Date(e.time)),
        method: pending?.method ?? '',
        url: pending?.url || response.finalUrl || '',
        response,
      }
      const history = [...s.httpHistory, entry].slice(-MAX_HTTP_HISTORY)
      let totalChars = history.reduce((sum, item) => sum + historyEntryChars(item), 0)
      while (history.length > 1 && totalChars > MAX_HTTP_HISTORY_CHARS) {
        totalChars -= historyEntryChars(history[0])
        history.shift()
      }
      return {
        ...s,
        lastResponse: response,
        httpSelectedId: entry.id,
        httpHistory: history,
        httpPendingRequest: null,
        logs: ctx.pushLog(s.logs, { kind: 'event', text: 'HTTP 响应', detail: JSON.stringify(e.data) }),
      }
    }
    if (e.type === 'error') {
      const msg = (e.data as { message?: string })?.message ?? 'unknown error'
      return {
        ...s,
        httpPendingRequest: null,
        logs: ctx.pushLog(s.logs, { kind: 'error', text: `http error: ${msg}` }),
      }
    }
    return s
  },
}

export const reduceMqttEvent: DriverEventHandlers = {
  onClose: (s, e, ctx, reason) => ({
    mqttMessages: [...s.mqttMessages, {
      id: ctx.nextId(),
      direction: 'none' as const,
      payload: `连接已断开${reason ? `：${reason}` : ''}`,
      time: ctx.timeString(new Date(e.time)),
    }].slice(-MAX_MESSAGES),
  }),
  onEvent: (s, e, ctx) => {
    if (e.sessionId !== s.activeSessionId) return s
    if (e.type === 'error') {
      const message = (e.data as { message?: string })?.message ?? 'unknown error'
      return { ...s, mqttMessages: [...s.mqttMessages, {
        id: ctx.nextId(), direction: 'none' as const, payload: message, time: ctx.timeString(new Date(e.time)),
      }].slice(-MAX_MESSAGES) }
    }
    if (e.type === 'message') {
      const d = (e.data ?? {}) as Omit<MqttMessageEntry, 'id' | 'time' | 'direction'> & { linkState?: string }
      if (d.linkState) {
        if (d.linkState === 'down') return { ...s, linkDown: { driver: 'mqtt', time: ctx.timeString(new Date(e.time)) } }
        ctx.lastErrorText.delete(e.sessionId)
        return {
          ...s,
          linkDown: null,
          mqttMessages: [...s.mqttMessages, {
            id: ctx.nextId(), direction: 'none' as const, payload: '连接已恢复', time: ctx.timeString(new Date(e.time)),
          }].slice(-MAX_MESSAGES),
        }
      }
      return { ...s, mqttMessages: [...s.mqttMessages, {
        ...d,
        id: ctx.nextId(),
        direction: (e.direction ?? 'none') as MqttMessageEntry['direction'],
        time: ctx.timeString(new Date(e.time)),
      }].slice(-MAX_MESSAGES) }
    }
    return s
  },
}

export const reduceSshEvent: DriverEventHandlers = {
  onEvent: (s, e, ctx) => {
    if (e.sessionId !== s.activeSessionId) return s
    const d = (e.data ?? {}) as { text?: string; message?: string }
    const text = d.text ?? d.message ?? (e.type === 'open' ? '会话已建立' : '')
    if (text && e.type !== 'close') ctx.emitSshOutput(text)
    return s
  },
}

// 帧记录与输出流对所有上报 frame / message 事件的驱动通用，按 sessionId 标记归属。
export const reduceFrameAndStreamEvent: DriverEventHandlers = {
  onEvent: (s, e, ctx) => {
    if (e.sessionId !== s.activeSessionId) return s
    const d = (e.data ?? {}) as {
      text?: string; message?: string; payload?: string; base64?: string
      bytes?: number; binary?: boolean; heartbeat?: boolean; control?: boolean
    }
    let next = s
    if (e.type === 'frame') {
      const text = d.binary ? `base64: ${d.base64 ?? ''}` : d.message ?? ''
      next = {
        ...next,
        frames: [...next.frames, {
          id: ctx.nextId(),
          sessionId: e.sessionId,
          direction: e.direction ?? 'none',
          text,
          time: ctx.timeString(new Date(e.time)),
          bytes: d.bytes ?? new TextEncoder().encode(text).length,
          binary: Boolean(d.binary),
          heartbeat: Boolean(d.heartbeat),
          control: Boolean(d.control),
        }].slice(-MAX_MESSAGES),
      }
    }
    const text = d.binary ? `base64: ${d.base64 ?? ''}` : d.text ?? d.message ?? d.payload ?? (e.type === 'open' ? '会话已建立' : '')
    if (e.type !== 'frame' && text) {
      next = {
        ...next,
        stream: [...next.stream, {
          id: ctx.nextId(),
          direction: e.direction ?? 'none',
          text,
          time: ctx.timeString(new Date(e.time)),
          heartbeat: d.heartbeat,
        }].slice(-MAX_MESSAGES),
      }
    }
    return next
  },
}
