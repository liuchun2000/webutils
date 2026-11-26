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

class RpcClient {
  private ws: WebSocket | null = null
  private nextId = 1
  private pending = new Map<number, { resolve: (v: unknown) => void; reject: (e: Error) => void }>()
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

    ws.onopen = () => this.setStatus('open')
    ws.onclose = () => {
      this.setStatus('closed')
      this.rejectAllPending(new Error('connection closed'))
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

  // call 发起一次 RPC 调用
  call<T = unknown>(method: string, params?: unknown): Promise<T> {
    const id = this.nextId++
    return new Promise<T>((resolve, reject) => {
      this.pending.set(id, {
        resolve: resolve as (v: unknown) => void,
        reject: reject as (e: Error) => void,
      })
      this.ws?.send(JSON.stringify({ id, method, params: params ?? {} }))
    })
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

  private rejectAllPending(err: Error) {
    this.pending.forEach((p) => p.reject(err))
    this.pending.clear()
  }
}

export const rpc = new RpcClient()
