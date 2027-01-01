// WS RPC 客户端的线路语义单测：排队、重连、超时与事件分发。
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { CALL_TIMEOUT_MS, type SessionEvent } from './rpc'

type RpcClient = typeof import('./rpc')['rpc']
type Status = 'connecting' | 'open' | 'closed'

class FakeWebSocket {
  static readonly OPEN = 1
  static readonly CLOSING = 2
  static readonly CLOSED = 3
  static instances: FakeWebSocket[] = []

  readyState = 0
  sent: string[] = []
  onopen: (() => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  onmessage: ((ev: { data: string }) => void) | null = null

  constructor(readonly url: string) {
    FakeWebSocket.instances.push(this)
  }

  send(payload: string) {
    this.sent.push(payload)
  }

  open() {
    this.readyState = FakeWebSocket.OPEN
    this.onopen?.()
  }

  close() {
    this.readyState = FakeWebSocket.CLOSED
    this.onclose?.()
  }

  emit(msg: unknown) {
    this.onmessage?.({ data: JSON.stringify(msg) })
  }
}

let rpc: RpcClient

beforeEach(async () => {
  vi.useFakeTimers()
  vi.resetModules()
  vi.stubGlobal('WebSocket', FakeWebSocket)
  vi.stubGlobal('location', { protocol: 'http:', host: '127.0.0.1:8421' })
  FakeWebSocket.instances = []
  ;({ rpc } = await import('./rpc'))
  rpc.connect()
})

afterEach(() => {
  rpc.disconnect()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

const latestSocket = () => FakeWebSocket.instances[FakeWebSocket.instances.length - 1]
const reply = (socket: FakeWebSocket, id: number, result: unknown) =>
  socket.emit({ id, ok: true, result })
const fail = (socket: FakeWebSocket, id: number, error: string) =>
  socket.emit({ id, ok: false, error })

describe('RpcClient', () => {
  it('连接就绪前的调用先入队，open 后按序发送', async () => {
    const first = rpc.call('info')
    const second = rpc.call('ping')
    expect(FakeWebSocket.instances).toHaveLength(1)
    expect(latestSocket().sent).toHaveLength(0)

    const ws = latestSocket()
    ws.open()
    expect(ws.sent).toHaveLength(2)
    const [a, b] = ws.sent.map((s) => JSON.parse(s))
    expect([a.method, b.method]).toEqual(['info', 'ping'])

    reply(ws, a.id, { version: '0.1.0', drivers: ['http'] })
    reply(ws, b.id, { pong: true })
    await expect(first).resolves.toEqual({ version: '0.1.0', drivers: ['http'] })
    await expect(second).resolves.toEqual({ pong: true })
  })

  it('断线时只拒绝已发请求，保留未发请求并在重连后发送', async () => {
    const ws = latestSocket()
    ws.open()
    const inflight = rpc.call('session.send', { sessionId: 'http-1', data: {} })
    const sent = JSON.parse(ws.sent[0])
    reply(ws, sent.id, { sent: true })
    await inflight

    const aborted = rpc.call('info')
    ws.close()
    await expect(aborted).rejects.toThrow('WebSocket connection closed')

    const queued = rpc.call('ping')
    expect(FakeWebSocket.instances).toHaveLength(2)
    const ws2 = latestSocket()
    ws2.open()
    expect(ws2.sent).toHaveLength(1)
    const pending = JSON.parse(ws2.sent[0])
    expect(pending.method).toBe('ping')
    reply(ws2, pending.id, { pong: true })
    await expect(queued).resolves.toEqual({ pong: true })
    // 原有的 1500ms 重连定时器不应再建一条连接
    vi.advanceTimersByTime(1500)
    expect(FakeWebSocket.instances).toHaveLength(2)
  })

  it('RPC 错误归一化 session not found 供 store 识别', async () => {
    const ws = latestSocket()
    ws.open()
    const p = rpc.call('session.send', { sessionId: 'gone', data: {} })
    const { id } = JSON.parse(ws.sent[0])
    fail(ws, id, 'session "gone" not found')
    await expect(p).rejects.toThrow('session not found')
  })

  it('分发 session.event 并支持取消订阅', async () => {
    const seen: unknown[] = []
    const stop = rpc.onEvent((e: SessionEvent) => seen.push(e))
    const ws = latestSocket()
    ws.open()
    const event = { sessionId: 'http-1', driver: 'http', type: 'message', time: '12:00:00' }
    ws.emit({ event: 'session.event', data: event })
    stop()
    ws.emit({ event: 'session.event', data: event })
    expect(seen).toEqual([event])
  })

  it('区分连接等待超时与调用超时', async () => {
    const waiting = rpc.call('info')
    vi.advanceTimersByTime(14_999)
    expect(FakeWebSocket.instances).toHaveLength(1)
    vi.advanceTimersByTime(1)
    await expect(waiting).rejects.toThrow('WebSocket connection timed out')

    const ws = latestSocket()
    ws.open()
    const inflight = rpc.call('session.send')
    vi.advanceTimersByTime(CALL_TIMEOUT_MS - 1)
    expect(ws.sent).toHaveLength(1)
    vi.advanceTimersByTime(1)
    await expect(inflight).rejects.toThrow('WebSocket request timed out')
    expect(CALL_TIMEOUT_MS).toBeGreaterThan(3_600_000)
  })

  it('主动断开后不自动重连', () => {
    const ws = latestSocket()
    ws.open()
    rpc.disconnect()
    expect(ws.readyState).toBe(FakeWebSocket.CLOSED)
    vi.advanceTimersByTime(5000)
    expect(FakeWebSocket.instances).toHaveLength(1)
  })

  it('状态监听在连接、断开时收到通知', () => {
    const statuses: Status[] = []
    rpc.onStatus((s: Status) => statuses.push(s))
    latestSocket().open()
    latestSocket().close()
    expect(statuses).toEqual(['open', 'closed'])
  })
})
