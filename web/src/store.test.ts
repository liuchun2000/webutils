// store 的会话生命周期单测：RPC 编排、代理变更重建、断线清理与错误兜底。
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { SessionEvent } from './lib/rpc'

type AppState = ReturnType<typeof import('./store')['useApp']['getState']>

type Status = 'connecting' | 'open' | 'closed'

interface FakeRpc {
  calls: { method: string; params: unknown }[]
  handlers: Map<string, (params: unknown) => unknown | Promise<unknown>>
  connect: ReturnType<typeof vi.fn>
  call: ReturnType<typeof vi.fn>
  emitStatus: (status: Status) => void
  emitEvent: (event: SessionEvent) => void
}

function createFakeRpc(): FakeRpc {
  const statusListeners = new Set<(s: Status) => void>()
  const eventListeners = new Set<(e: SessionEvent) => void>()
  const handlers = new Map<string, (params: unknown) => unknown | Promise<unknown>>([
    ['info', () => ({ version: '0.1.0', drivers: ['http', 'tcp'] })],
    ['session.create', () => ({ sessionId: 'http-1' })],
    ['session.send', () => ({ sent: true })],
    ['session.close', () => ({ closed: true })],
  ])
  const calls: { method: string; params: unknown }[] = []
  const rpc = {
    calls,
    handlers,
    connect: vi.fn(),
    call: vi.fn(async (method: string, params?: unknown) => {
      calls.push({ method, params })
      const handler = handlers.get(method)
      if (!handler) throw new Error(`unexpected method: ${method}`)
      try {
        return await handler(params)
      } catch (err) {
        // 与 rpc.ts 的响应错误处理保持一致：归一化 session not found 文本。
        const msg = err instanceof Error ? err.message : String(err)
        throw new Error(msg.replace(/session "[^"]+" not found/g, 'session not found'), { cause: err })
      }
    }),
    onStatus: vi.fn((fn: (s: Status) => void) => {
      statusListeners.add(fn)
      return () => statusListeners.delete(fn)
    }),
    onEvent: vi.fn((fn: (e: SessionEvent) => void) => {
      eventListeners.add(fn)
      return () => eventListeners.delete(fn)
    }),
    emitStatus: (status: Status) => statusListeners.forEach((fn) => fn(status)),
    emitEvent: (event: SessionEvent) => eventListeners.forEach((fn) => fn(event)),
  }
  return rpc
}

let fakeRpc: FakeRpc
let useApp: typeof import('./store')['useApp']

beforeEach(async () => {
  vi.resetModules()
  vi.stubGlobal('window', {})
  fakeRpc = createFakeRpc()
  vi.doMock('./lib/rpc', () => ({ rpc: fakeRpc }))
  ;({ useApp } = await import('./store'))
  useApp.setState({
    status: 'connecting', drivers: [], version: '', logs: [], sending: false,
    activeDriver: 'http', activeSessionId: null, lastDisconnect: null, linkDown: null,
    stream: [], frames: [], mqttMessages: [],
    httpSessionId: null, httpSessionProxyKey: null, lastResponse: null, httpStreaming: null,
    httpHistory: [], httpPendingRequest: null, httpSelectedId: null,
  })
})

const methodCalls = (method: string) => fakeRpc.calls.filter((c) => c.method === method)
const event = (overrides: Partial<SessionEvent> = {}): SessionEvent => ({
  sessionId: 'http-1', driver: 'http', type: 'open', time: '2026-12-24T12:00:00Z', ...overrides,
})

describe('store.init', () => {
  it('连接就绪后拉取服务信息，WS 关闭时清空会话运行时', async () => {
    const stop = useApp.getState().init()
    expect(fakeRpc.connect).toHaveBeenCalledTimes(1)
    await vi.waitFor(() => expect(useApp.getState().version).toBe('0.1.0'))
    expect(useApp.getState().drivers).toEqual(['http', 'tcp'])

    useApp.setState({
      activeSessionId: 'http-1',
      stream: [{ id: 1, direction: 'out', text: 'hello', time: '12:00:00' }],
      frames: [{ id: 1, sessionId: 'http-1', time: '12:00:00', direction: 'out', text: 'x', bytes: 1, binary: false, heartbeat: false, control: false }],
      mqttMessages: [{ id: 1, time: '12:00:00', direction: 'in', payload: 'a' }],
    })
    fakeRpc.emitStatus('closed')
    expect(useApp.getState()).toMatchObject({
      status: 'closed', activeSessionId: null, stream: [], frames: [], mqttMessages: [],
      lastDisconnect: null, linkDown: null,
    })
    stop()
  })
})

describe('store.sendHttpRequest', () => {
  const baseReq = { method: 'get', url: 'http://example.com', headers: 'X-A: 1\nX-B: two', body: '' }

  it('解析请求头、复用会话并翻译 session not found 重建重试', async () => {
    let creates = 0
    let sends = 0
    fakeRpc.handlers.set('session.create', () => ({ sessionId: `http-${++creates}` }))
    fakeRpc.handlers.set('session.send', () => {
      if (++sends === 1) throw new Error('session "http-1" not found')
      return { sent: true }
    })

    await useApp.getState().sendHttpRequest(baseReq)
    expect(creates).toBe(2)
    expect(methodCalls('session.send')).toHaveLength(2)
    expect(fakeRpc.calls.find((c) => c.method === 'session.send')?.params).toMatchObject({
      data: { method: 'get', url: 'http://example.com', headers: { 'X-A': ['1'], 'X-B': ['two'] } },
    })
    expect(useApp.getState().sending).toBe(false)
    expect(useApp.getState().httpSessionId).toBe('http-2')
    expect(useApp.getState().httpPendingRequest).toEqual({ method: 'GET', url: 'http://example.com' })
    expect(useApp.getState().logs.some((l) => l.kind === 'error')).toBe(false)
  })

  it('请求开启流式查看时在 data 中携带 stream 标记', async () => {
    await useApp.getState().sendHttpRequest({ ...baseReq, stream: true })
    expect(fakeRpc.calls.find((c) => c.method === 'session.send')?.params).toMatchObject({
      data: { method: 'get', url: 'http://example.com', stream: true },
    })
  })

  it('代理变更时先关闭旧会话再以新代理重建，重试携带同一代理', async () => {
    let creates = 0
    let sends = 0
    const proxy = { type: 'socks5h' as const, host: '127.0.0.1', port: 1080, username: '', password: '' }
    fakeRpc.handlers.set('session.create', () => ({ sessionId: `http-${++creates}` }))
    fakeRpc.handlers.set('session.send', () => {
      if (++sends === 2) throw new Error('session "http-2" not found')
      return { sent: true }
    })

    await useApp.getState().sendHttpRequest(baseReq)
    await useApp.getState().sendHttpRequest({ ...baseReq, proxy })
    expect(methodCalls('session.close')).toEqual([{ method: 'session.close', params: { sessionId: 'http-1' } }])
    expect(creates).toBe(3)
    expect(methodCalls('session.create').map((c) => c.params)).toEqual([
      { driver: 'http', config: {} },
      { driver: 'http', config: { proxy } },
      { driver: 'http', config: { proxy } },
    ])
    expect(useApp.getState().httpSessionId).toBe('http-3')
    expect(useApp.getState().httpSessionProxyKey).toBe(JSON.stringify({ proxy, followRedirects: false, skipTlsVerify: false }))
  })

  it('保留同名重复请求头，并传递超时与重定向/TLS 选项', async () => {
    await useApp.getState().sendHttpRequest({
      method: 'post',
      url: 'https://example.test/api',
      headers: 'Cookie: a=1\nCookie: b=2\nX-Trace: 1',
      body: '{"x":1}',
      timeoutMs: 5000,
      followRedirects: true,
      skipTlsVerify: true,
    })
    expect(methodCalls('session.create')[0].params).toEqual({
      driver: 'http',
      config: { followRedirects: true, skipTlsVerify: true },
    })
    expect(methodCalls('session.send')[0].params).toMatchObject({
      data: {
        method: 'post',
        url: 'https://example.test/api',
        headers: { Cookie: ['a=1', 'b=2'], 'X-Trace': ['1'] },
        body: '{"x":1}',
        timeoutMs: 5000,
      },
    })
  })

  it('multipart 模式发送字段数组并忽略原始 body', async () => {
    await useApp.getState().sendHttpRequest({
      method: 'post',
      url: 'https://example.test/upload',
      headers: '',
      body: 'raw-body-should-be-ignored',
      multipart: [
        { name: 'title', value: 'hello' },
        { name: 'file', fileName: 'a.bin', contentType: 'application/octet-stream', base64: 'AP/+' },
      ],
    })
    const data = methodCalls('session.send')[0].params as { data: Record<string, unknown> }
    expect(data.data).toMatchObject({
      method: 'post',
      url: 'https://example.test/upload',
      multipart: [
        { name: 'title', value: 'hello' },
        { name: 'file', fileName: 'a.bin', contentType: 'application/octet-stream', base64: 'AP/+' },
      ],
    })
    expect(data.data).not.toHaveProperty('body')
  })

  it('请求进行中忽略重复发送，取消时关闭会话并清理状态', async () => {
    let release: () => void = () => {}
    fakeRpc.handlers.set('session.send', () => new Promise((resolve) => {
      release = () => resolve({ sent: true })
    }))
    const first = useApp.getState().sendHttpRequest(baseReq)
    await vi.waitFor(() => expect(methodCalls('session.send')).toHaveLength(1))
    expect(useApp.getState().sending).toBe(true)
    await useApp.getState().sendHttpRequest(baseReq)
    expect(methodCalls('session.send')).toHaveLength(1)
    await useApp.getState().cancelHttpRequest()
    expect(methodCalls('session.close')).toHaveLength(1)
    expect(useApp.getState().httpSessionId).toBeNull()
    release()
    await first
  })

  it('非 session not found 失败记录错误日志并复位 sending', async () => {
    fakeRpc.handlers.set('session.send', () => { throw new Error('network down') })
    await useApp.getState().sendHttpRequest(baseReq)
    expect(useApp.getState().sending).toBe(false)
    expect(useApp.getState().httpPendingRequest).toBeNull()
    expect(useApp.getState().logs.some((l) => l.kind === 'error' && l.text.includes('network down'))).toBe(true)
  })

  it('保留响应历史，支持切换历史响应与清空', () => {
    const first = { status: 200, statusText: 'OK', headers: {}, body: 'one', durationMs: 1 }
    const second = { status: 201, statusText: 'Created', headers: {}, body: 'two', durationMs: 2 }
    const history = [
      { id: 11, time: '12:00:00', method: 'GET', url: 'http://example.com/one', response: first },
      { id: 12, time: '12:00:01', method: 'POST', url: 'http://example.com/two', response: second },
    ]
    useApp.setState({ lastResponse: second, httpHistory: history, httpSelectedId: 12 })

    useApp.getState().selectHttpResponse(11)
    expect(useApp.getState().lastResponse).toEqual(first)
    expect(useApp.getState().httpSelectedId).toBe(11)

    useApp.getState().selectHttpResponse(999)
    expect(useApp.getState().httpSelectedId).toBe(11)

    useApp.getState().clearResponse()
    expect(useApp.getState()).toMatchObject({ lastResponse: null, httpHistory: [], httpSelectedId: null })
  })
})

describe('store.createSession / closeSession / setActiveDriver', () => {
  const stream = [{ id: 1, direction: 'out', text: 'hello', time: '12:00:00' }]

  it('创建新会话前关闭旧会话并清空运行时状态，旧会话关闭失败不阻断', async () => {
    fakeRpc.handlers.set('session.close', () => { throw new Error('already gone') })
    useApp.setState({ activeSessionId: 'ssh-1', stream: stream as AppState['stream'] })
    const sid = await useApp.getState().createSession('tcp', { proxy: undefined })
    expect(methodCalls('session.close')).toEqual([{ method: 'session.close', params: { sessionId: 'ssh-1' } }])
    expect(sid).toBe('http-1')
    expect(useApp.getState().stream).toEqual([])
    expect(useApp.getState().logs.some((l) => l.kind === 'error' && l.text.includes('close previous session failed'))).toBe(true)
  })

  it('主动关闭保留 stream 时不留下断开说明，普通关闭清空会话运行时', async () => {
    useApp.setState({ activeSessionId: 'tcp-1', stream: stream as AppState['stream'] })
    await useApp.getState().closeSession('tcp-1', true)
    expect(useApp.getState()).toMatchObject({
      activeSessionId: null, stream, lastDisconnect: null, linkDown: null,
    })

    useApp.setState({ activeSessionId: 'tcp-2', stream: stream as AppState['stream'] })
    await useApp.getState().closeSession('tcp-2')
    expect(useApp.getState()).toMatchObject({ activeSessionId: null, stream: [] })
  })

  it('关闭已失效会话时吞掉 session not found，但抛出其他错误', async () => {
    await expect(useApp.getState().closeSession('http-1')).resolves.toBeUndefined()
    fakeRpc.handlers.set('session.close', () => { throw new Error('server down') })
    await expect(useApp.getState().closeSession('http-1')).rejects.toThrow('server down')
  })

  it('切换驱动时关闭通用会话与 HTTP 会话两个槽位', () => {
    useApp.setState({ activeSessionId: 'ssh-1', httpSessionId: 'http-1' })
    useApp.getState().setActiveDriver('mqtt')
    expect(useApp.getState()).toMatchObject({ activeDriver: 'mqtt', activeSessionId: null, httpSessionId: null })
    expect(methodCalls('session.close').map((c) => c.params)).toEqual([
      { sessionId: 'ssh-1' }, { sessionId: 'http-1' },
    ])
  })

  it('事件订阅把驱动推送写入状态并在 init 卸载时解绑', () => {
    useApp.setState({ httpSessionId: 'http-1' })
    const stop = useApp.getState().init()
    fakeRpc.emitEvent(event({ type: 'message', data: { status: 200, statusText: 'OK', headers: {}, body: 'hi', durationMs: 5 } }))
    expect(useApp.getState().lastResponse).toMatchObject({ status: 200, body: 'hi' })
    expect(useApp.getState().httpHistory).toHaveLength(1)
    stop()
    fakeRpc.emitEvent(event({ type: 'message', data: { status: 404, statusText: 'NF', headers: {}, body: '', durationMs: 1 } }))
    expect(useApp.getState().lastResponse).toMatchObject({ status: 200 })
  })
})
