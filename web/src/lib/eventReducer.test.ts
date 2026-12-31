import { describe, expect, it } from 'vitest'
import type { SessionEvent } from './rpc'
import {
  createEventContext,
  emptyEventSlice,
  MAX_HTTP_HISTORY,
  MAX_HTTP_HISTORY_CHARS,
  reduceSessionEvent,
  type EventSlice,
} from './eventReducer'
import { DRIVER_HANDLERS } from '../drivers/registry'

let seq = 0
function setup(activeDriver = 'ws') {
  const sshOut: string[] = []
  const ctx = createEventContext({
    nextId: () => ++seq,
    emitSshOutput: (text) => sshOut.push(text),
  })
  ctx.timeString = () => '12:00:00'
  let current: EventSlice = { ...emptyEventSlice(), activeDriver }
  const apply = (e: SessionEvent, from: EventSlice = current) => {
    current = reduceSessionEvent(from, e, ctx, DRIVER_HANDLERS)
    return current
  }
  const mk = (
    driver: string,
    type: SessionEvent['type'],
    sessionId: string,
    data?: unknown,
    direction?: SessionEvent['direction'],
  ): SessionEvent => ({
    sessionId, driver, type, direction, data, time: '2026-01-01T12:00:00Z',
  })
  return { ctx, apply, mk, sshOut }
}

describe('reduceSessionEvent', () => {
  it('records HTTP responses into history and clears the pending request', () => {
    const { apply, mk } = setup('http')
    const resp = {
      status: 200, statusText: 'OK', headers: {}, body: 'hi', durationMs: 3,
      finalUrl: 'https://example.com/redirected', truncated: true,
    }
    const base: EventSlice = {
      ...emptyEventSlice(),
      activeDriver: 'http',
      httpSessionId: 'http-1',
      httpPendingRequest: { method: 'POST', url: 'https://example.com/submit' },
    }
    const s1 = apply(mk('http', 'message', 'http-1', resp), base)
    expect(s1.lastResponse).toEqual(resp)
    expect(s1.httpHistory).toHaveLength(1)
    expect(s1.httpHistory[0]).toMatchObject({
      method: 'POST', url: 'https://example.com/submit', time: '12:00:00', response: resp,
    })
    expect(s1.httpSelectedId).toBe(s1.httpHistory[0].id)
    expect(s1.httpPendingRequest).toBeNull()
    expect(s1.logs.at(-1)?.text).toBe('HTTP 响应')

    const s2 = apply(
      mk('http', 'error', 'http-1', { message: 'boom' }),
      { ...s1, httpPendingRequest: { method: 'GET', url: 'https://example.com/next' } },
    )
    expect(s2.logs.at(-1)?.text).toContain('http error: boom')
    expect(s2.httpPendingRequest).toBeNull()
  })

  it('ignores HTTP events from a stale session', () => {
    const { apply, mk } = setup('http')
    const base: EventSlice = { ...emptyEventSlice(), activeDriver: 'http', httpSessionId: 'http-new' }
    const state = apply(
      mk('http', 'message', 'http-old', { status: 200, statusText: 'OK', headers: {}, body: 'old', durationMs: 1 }),
      base,
    )
    expect(state.lastResponse).toBeNull()
    expect(state.httpHistory).toHaveLength(0)
  })

  it('keeps only the latest HTTP history entries', () => {
    const { apply, mk } = setup('http')
    let state: EventSlice = { ...emptyEventSlice(), activeDriver: 'http', httpSessionId: 'http-1' }
    for (let i = 0; i < MAX_HTTP_HISTORY + 5; i++) {
      state = apply(
        mk('http', 'message', 'http-1', { status: 200, statusText: 'OK', headers: {}, body: String(i), durationMs: 1 }),
        state,
      )
    }
    expect(state.httpHistory).toHaveLength(MAX_HTTP_HISTORY)
    expect(state.httpHistory[0].response.body).toBe('5')
    expect(state.httpHistory.at(-1)?.response.body).toBe(String(MAX_HTTP_HISTORY + 4))
  })

  it('trims HTTP history by total content size while keeping the newest entry', () => {
    const { apply, mk } = setup('http')
    let state: EventSlice = { ...emptyEventSlice(), activeDriver: 'http', httpSessionId: 'http-1' }
    const big = 'x'.repeat(MAX_HTTP_HISTORY_CHARS / 2 + 1)
    for (let i = 0; i < 3; i++) {
      state = apply(
        mk('http', 'message', 'http-1', { status: 200, statusText: 'OK', headers: {}, body: big, durationMs: 1 }),
        state,
      )
    }
    expect(state.httpHistory).toHaveLength(1)
    expect(state.httpHistory[0].response.body).toBe(big)
  })

  it('sets active session on open and reports disconnect reason on passive close', () => {
    const { apply, mk } = setup('ssh')
    expect(apply(mk('ssh', 'open', 'ssh-1')).activeSessionId).toBe('ssh-1')
    apply(mk('ssh', 'error', 'ssh-1', { message: 'EOF' }))
    const closed = apply(mk('ssh', 'close', 'ssh-1'))
    expect(closed.activeSessionId).toBeNull()
    expect(closed.lastDisconnect).toEqual({ driver: 'ssh', reason: 'EOF', time: '12:00:00' })
  })

  it('skips disconnect notice when user closes the session', () => {
    const { ctx, apply, mk } = setup('ssh')
    apply(mk('ssh', 'open', 'ssh-1'))
    ctx.userClosedSessionId = 'ssh-1'
    const closed = apply(mk('ssh', 'close', 'ssh-1'))
    expect(closed.lastDisconnect).toBeNull()
    expect(ctx.userClosedSessionId).toBeNull()
  })

  it('preserves probe stream when closing a probe session', () => {
    const { ctx, apply, mk } = setup('tcp')
    apply(mk('tcp', 'open', 'tcp-1'))
    const probed = apply(mk('tcp', 'message', 'tcp-1', { connected: true, message: 'ok' }))
    expect(probed.stream.map((s) => s.text)).toContain('ok')
    ctx.preservedCloseSessionId = 'tcp-1'
    const closed = apply(mk('tcp', 'close', 'tcp-1'))
    expect(closed.stream).toHaveLength(probed.stream.length)
    expect(closed.lastDisconnect).toBeNull()
  })

  it('keeps MQTT history on passive close and tracks link state', () => {
    const { apply, mk } = setup('mqtt')
    apply(mk('mqtt', 'open', 'mqtt-1'))
    const messaged = apply(mk('mqtt', 'message', 'mqtt-1', { topic: 'a', payload: '1' }, 'in'))
    expect(messaged.mqttMessages).toHaveLength(1)

    // 二进制载荷与 MQTT 5.0 属性应原样保留，供消息面板展示。
    const binaryMsg = apply(mk('mqtt', 'message', 'mqtt-1', {
      topic: 'bin', binary: true, base64: 'AP/+', bytes: 3,
      properties: { contentType: 'application/octet-stream', userProperties: [{ key: 'k', value: 'v' }] },
    }, 'in'))
    expect(binaryMsg.mqttMessages.at(-1)).toMatchObject({
      topic: 'bin', binary: true, base64: 'AP/+', bytes: 3,
      properties: { contentType: 'application/octet-stream', userProperties: [{ key: 'k', value: 'v' }] },
    })

    const down = apply(mk('mqtt', 'message', 'mqtt-1', { linkState: 'down' }))
    expect(down.linkDown).toEqual({ driver: 'mqtt', time: '12:00:00' })
    expect(down.mqttMessages).toHaveLength(2)

    const up = apply(mk('mqtt', 'message', 'mqtt-1', { linkState: 'up' }))
    expect(up.linkDown).toBeNull()
    expect(up.mqttMessages.at(-1)?.payload).toBe('连接已恢复')

    apply(mk('mqtt', 'error', 'mqtt-1', { message: 'EOF' }))
    const closed = apply(mk('mqtt', 'close', 'mqtt-1'))
    expect(closed.mqttMessages.length).toBeGreaterThan(3)
    expect(closed.mqttMessages.at(-1)?.payload).toBe('连接已断开：EOF')
    expect(closed.lastDisconnect?.reason).toBe('EOF')
  })

  it('routes SSH output through the direct listener instead of state', () => {
    const { apply, mk, sshOut } = setup('ssh')
    apply(mk('ssh', 'open', 'ssh-1'))
    const written = apply(mk('ssh', 'message', 'ssh-1', { text: 'hello' }, 'in'))
    expect(sshOut).toEqual(['会话已建立', 'hello'])
    expect(written.stream).toHaveLength(0)
  })

  it('stores frames by session and ignores events from other sessions', () => {
    const { apply, mk } = setup('ws')
    apply(mk('ws', 'open', 'ws-1'))
    const framed = apply(mk('ws', 'frame', 'ws-1', { message: 'ping', bytes: 4, heartbeat: true }, 'out'))
    expect(framed.frames).toHaveLength(1)
    expect(framed.frames[0]).toMatchObject({ sessionId: 'ws-1', text: 'ping', bytes: 4, heartbeat: true })

    const ignored = apply(mk('ws', 'frame', 'ws-2', { message: 'other' }, 'in'))
    expect(ignored.frames).toHaveLength(1)
  })

  it('renders binary frames and messages as base64', () => {
    const { apply, mk } = setup('ws')
    apply(mk('ws', 'open', 'ws-1'))
    const framed = apply(mk('ws', 'frame', 'ws-1', { message: '', bytes: 4, binary: true, base64: 'AAEC/w==' }, 'out'))
    expect(framed.frames[0]).toMatchObject({ text: 'base64: AAEC/w==', bytes: 4, binary: true })
    const messaged = apply(mk('ws', 'message', 'ws-1', { message: '', binary: true, base64: 'AAEC/w==' }, 'in'))
    expect(messaged.stream.at(-1)?.text).toBe('base64: AAEC/w==')
  })

  it('handles unknown drivers without crashing', () => {
    const { apply, mk } = setup('custom')
    expect(apply(mk('custom', 'open', 'custom-1')).activeSessionId).toBe('custom-1')
    expect(apply(mk('custom', 'close', 'custom-1')).activeSessionId).toBeNull()
  })
})
