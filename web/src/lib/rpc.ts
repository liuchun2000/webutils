// WebSocket RPC 客户端。
// 与后端 internal/gateway 的线路协议一一对应：
//   请求:  {"id":n,"method":m,"params":p}  →  {"id":n,"ok":bool,...}
//   推送:  {"event":name,"data":...}

export interface SessionEvent {
  sessionId: string
  driver: string
  type: 'open' | 'message' | 'frame' | 'error' | 'close'
  direction?: 'in' | 'out' | 'none'
  data?: unknown
  time: string
}

type EventListener = (e: SessionEvent) => void
type StatusListener = (status: 'connecting' | 'open' | 'closed') => void

interface PendingCall {
  payload: string
  sent: boolean
  timer: ReturnType<typeof setTimeout>
  resolve: (v: unknown) => void
  reject: (e: Error) => void
}

const CONNECT_WAIT_MS = 15_000  // 等待 WS 就绪的上限
// 略大于后端请求超时上限（1 小时），避免长耗时请求被前端提前判超时。
export const CALL_TIMEOUT_MS = 3_660_000

class RpcClient {
  private ws: WebSocket | null = null
  private nextId = 1
  private pending = new Map<number, PendingCall>()
  private eventListeners = new Set<EventListener>()
  private statusListeners = new Set<StatusListener>()
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null
  private closedByUser = false

  connect() {
    if (this.ws && this.ws.readyState <= WebSocket.OPEN) return
    this.closedByUser = false
    this.setStatus('connecting')
    const proto = location.protocol === 'https:' ? 'wss' : 'ws'
    const ws = new WebSocket(`${proto}://${location.host}/ws`)
    this.ws = ws

    ws.onopen = () => {
      this.setStatus('open')
      this.flushPending()
    }
    ws.onclose = () => {
      this.setStatus('closed')
      this.rejectSentPending(new Error('WebSocket connection closed, please retry'))
      // 固定 1500ms 后重连（本地服务重启后自动恢复）
      if (!this.closedByUser && this.reconnectTimer === null) {
        this.reconnectTimer = setTimeout(() => {
          this.reconnectTimer = null
          this.connect()
        }, 1500)
      }
    }
    ws.onerror = () => ws.close()
    ws.onmessage = (ev) => {
      const msg = JSON.parse(ev.data as string)
      if (msg.id !== undefined && this.pending.has(msg.id)) {
        const p = this.pending.get(msg.id)!
        this.pending.delete(msg.id)
        clearTimeout(p.timer)
        if (msg.ok) p.resolve(msg.result)
        else p.reject(new Error((msg.error ?? 'rpc error').replace(/session "[^"]+" not found/g, 'session not found')))
      } else if (msg.event === 'session.event') {
        const e = msg.data as SessionEvent
        this.eventListeners.forEach((fn) => fn(e))
      }
    }
  }

  disconnect() {
    this.closedByUser = true
    this.ws?.close()
  }

  // call 发起一次 RPC 调用；连接未就绪时先入队，onopen 后再发送
  call<T = unknown>(method: string, params?: unknown): Promise<T> {
    if (!this.ws || this.ws.readyState >= WebSocket.CLOSING) this.connect()
    const id = this.nextId++
    const payload = JSON.stringify({ id, method, params: params ?? {} })
    return new Promise<T>((resolve, reject) => {
      this.pending.set(id, {
        payload,
        sent: false,
        timer: setTimeout(() => {}, 0),
        resolve: resolve as (v: unknown) => void,
        reject: reject as (e: Error) => void,
      })
      this.armTimeout(id)
      this.flushPending()
    })
  }

  private armTimeout(id: number) {
    const p = this.pending.get(id)!
    clearTimeout(p.timer)
    p.timer = setTimeout(() => {
      if (this.pending.delete(id)) {
        p.reject(new Error(p.sent ? 'WebSocket request timed out' : 'WebSocket connection timed out, check the local service'))
      }
    }, p.sent ? CALL_TIMEOUT_MS : CONNECT_WAIT_MS)
  }

  private flushPending() {
    const ws = this.ws
    if (!ws || ws.readyState !== WebSocket.OPEN) return
    for (const [id, p] of this.pending) {
      if (p.sent) continue
      try {
        ws.send(p.payload)
        p.sent = true
        this.armTimeout(id)
      } catch (err) {
        this.pending.delete(id)
        clearTimeout(p.timer)
        p.reject(err instanceof Error ? err : new Error(String(err)))
      }
    }
  }

  onEvent(fn: EventListener): () => void {
    this.eventListeners.add(fn)
    return () => this.eventListeners.delete(fn)
  }

  onStatus(fn: StatusListener): () => void {
    this.statusListeners.add(fn)
    return () => this.statusListeners.delete(fn)
  }

  private setStatus(s: 'connecting' | 'open' | 'closed') {
    this.statusListeners.forEach((fn) => fn(s))
  }

  // 只终止已发出的调用；尚未发出的继续留在队列里，等重连后发送
  private rejectSentPending(err: Error) {
    this.pending.forEach((p, id) => {
      if (!p.sent) return
      clearTimeout(p.timer)
      this.pending.delete(id)
      p.reject(err)
    })
  }
}

export const rpc = new RpcClient()
