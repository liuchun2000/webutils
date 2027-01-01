import { useState } from 'react'
import { useApp } from '../store'
import { useSavedValue } from '../lib/savedSettings'
import { toProxyPayload } from '../lib/proxy'
import { buildMqttConnectConfig, MQTT_MAX_KEEP_ALIVE, MQTT_NEVER_EXPIRE } from '../lib/mqttConnectConfig'
import { buildMqttPublishProperties, formatMqttProperties } from '../lib/mqttProperties'
import { normalizeBase64 } from '../lib/base64'
import { ProxyFields, useProxyState } from './ProxyFields'
import ConnectionStatus from './ConnectionStatus'

const inputClass = 'h-9 rounded border border-zinc-300 bg-white px-2 text-sm outline-none focus:border-teal-700'
const primaryClass = 'h-9 rounded bg-teal-800 px-3 text-sm font-medium text-white hover:bg-teal-900 disabled:opacity-50'
type Subscription = { topic: string; qos: number }

export default function MqttConsole() {
  const createSession = useApp((s) => s.createSession)
  const sendSession = useApp((s) => s.sendSession)
  const closeSession = useApp((s) => s.closeSession)
  const activeSessionId = useApp((s) => s.activeSessionId)
  const messages = useApp((s) => s.mqttMessages)
  const clearMessages = useApp((s) => s.clearMqttMessages)
  const [url, setUrl] = useSavedValue('mqtt.url', 'mqtt://127.0.0.1:1883')
  const [version, setVersion] = useSavedValue('mqtt.version', '3.1.1')
  const [clientId, setClientId] = useSavedValue('mqtt.clientId', 'webutils-client')
  const [username, setUsername] = useSavedValue('mqtt.username', '')
  const [password, setPassword] = useSavedValue('mqtt.password', '')
  const [skipTlsVerify, setSkipTlsVerify] = useSavedValue('mqtt.skipTlsVerify', false)
  const [autoReconnect, setAutoReconnect] = useSavedValue('mqtt.autoReconnect', false)
  // 5.0 的 autopaho 默认持续重连，偏好单独保存，缺省为开启。
  const [autoReconnectV5, setAutoReconnectV5] = useSavedValue('mqtt.autoReconnectV5', true)
  const [cleanStart, setCleanStart] = useSavedValue('mqtt.cleanStart', false)
  const [keepAlive, setKeepAlive] = useSavedValue('mqtt.keepAlive', '60')
  const [sessionExpiryInterval, setSessionExpiryInterval] = useSavedValue('mqtt.sessionExpiryInterval', '0')
  const [willEnabled, setWillEnabled] = useSavedValue('mqtt.willEnabled', false)
  const [willTopic, setWillTopic] = useSavedValue('mqtt.willTopic', '')
  const [willPayload, setWillPayload] = useSavedValue('mqtt.willPayload', '')
  const [willQos, setWillQos] = useSavedValue('mqtt.willQos', '0')
  const [willRetain, setWillRetain] = useSavedValue('mqtt.willRetain', false)
  const [subscribeTopic, setSubscribeTopic] = useSavedValue('mqtt.subscribeTopic', '')
  const [publishTopic, setPublishTopic] = useSavedValue('mqtt.publishTopic', '')
  const [payload, setPayload] = useSavedValue('mqtt.payload', '')
  const [subscribeQos, setSubscribeQos] = useSavedValue('mqtt.subscribeQos', '0')
  const [publishQos, setPublishQos] = useSavedValue('mqtt.publishQos', '0')
  const [publishRetain, setPublishRetain] = useSavedValue('mqtt.publishRetain', false)
  const [publishBinary, setPublishBinary] = useSavedValue('mqtt.publishBinary', false)
  const [propContentType, setPropContentType] = useSavedValue('mqtt.publishContentType', '')
  const [propResponseTopic, setPropResponseTopic] = useSavedValue('mqtt.publishResponseTopic', '')
  const [propCorrelationData, setPropCorrelationData] = useSavedValue('mqtt.publishCorrelationData', '')
  const [propMessageExpiry, setPropMessageExpiry] = useSavedValue('mqtt.publishMessageExpiry', '')
  const [propUserProperties, setPropUserProperties] = useSavedValue('mqtt.publishUserProperties', '')
  const [proxyState, proxySetters] = useProxyState('mqtt')
  const [subscriptions, setSubscriptions] = useState<Subscription[]>([])
  const [error, setError] = useState('')
  const [paramsOpen, setParamsOpen] = useState(true)
  const connected = Boolean(activeSessionId)
  const autoReconnectOn = version === '5.0' ? autoReconnectV5 : autoReconnect
  const setAutoReconnectOn = (value: boolean) => (version === '5.0' ? setAutoReconnectV5 : setAutoReconnect)(value)

  const send = async (action: string, extra: Record<string, unknown> = {}) => {
    if (!activeSessionId) return
    try { await sendSession(activeSessionId, { action, ...extra }); setError('') }
    catch (e) { setError(e instanceof Error ? e.message : String(e)) }
  }
  const connect = async () => {
    setError('')
    let sid: string
    try {
      sid = await createSession('mqtt', buildMqttConnectConfig({
        url, version, clientId, username, password, skipTlsVerify, autoReconnect: autoReconnectOn,
        cleanStart, keepAlive, sessionExpiryInterval,
        willEnabled, willTopic, willPayload, willQos, willRetain,
        proxy: toProxyPayload(proxyState),
      }))
      setParamsOpen(false)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      return
    }
    // 非自动重连时被动断开会回收会话，重连拿到的是全新 client，服务端没有任何
    // 订阅；而订阅列表是组件本地 state，跨断线仍然保留。必须把列表重新下发，
    // 否则会出现「列表显示已订阅、实际却收不到消息」。首次连接时列表为空，不执行。
    for (const item of subscriptions) {
      try { await sendSession(sid, { action: 'subscribe', topic: item.topic, subscribeQos: item.qos }) }
      catch (e) { setError(`failed to restore subscription ${item.topic}: ${e instanceof Error ? e.message : String(e)}`) }
    }
  }
  const disconnect = async () => {
    if (!activeSessionId) return
    try { await closeSession(activeSessionId); setSubscriptions([]); setParamsOpen(true) }
    catch (e) { setError(e instanceof Error ? e.message : String(e)) }
  }
  const subscribe = async () => {
    const value = subscribeTopic.trim()
    if (!value) return
    const qos = Number(subscribeQos)
    await send('subscribe', { topic: value, subscribeQos: qos })
    setSubscriptions((items) => items.some(item => item.topic === value) ? items.map(item => item.topic === value ? { topic: value, qos } : item) : [...items, { topic: value, qos }])
  }
  const unsubscribe = async (value: string) => {
    await send('unsubscribe', { topic: value }); setSubscriptions((items) => items.filter((item) => item.topic !== value))
  }
  const publish = async () => {
    if (!publishTopic.trim()) return
    const extra: Record<string, unknown> = { topic: publishTopic.trim(), publishQos: Number(publishQos), retain: publishRetain }
    if (publishBinary) {
      const normalized = normalizeBase64(payload)
      if (normalized === null) { setError('binary content must be valid Base64 text'); return }
      extra.binary = true
      extra.base64 = normalized
    } else {
      extra.payload = payload
    }
    // 消息属性仅 MQTT 5.0 支持；低版本不发送，由后端对显式属性返回明确错误。
    if (version === '5.0') {
      const built = buildMqttPublishProperties({
        contentType: propContentType,
        responseTopic: propResponseTopic,
        correlationData: propCorrelationData,
        messageExpiry: propMessageExpiry,
        userProperties: propUserProperties,
      })
      if (!built.ok) { setError(built.error); return }
      if (built.properties) extra.properties = built.properties
    }
    await send('publish', extra)
  }

  return <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto">
    <section className="border border-zinc-200 bg-white p-3">
      <div className="mb-3 flex items-center justify-between"><h2 className="text-sm font-medium text-zinc-700">MQTT 客户端</h2><span className={`text-xs ${connected ? 'text-emerald-700' : 'text-zinc-400'}`}>{connected ? '已连接' : '未连接'}</span></div>
      <div className="flex flex-wrap items-start gap-2">
        <details open={connected ? paramsOpen : true} onToggle={e => connected && setParamsOpen(e.currentTarget.open)} className="min-w-0 flex-1 text-xs text-zinc-600">
          <summary className="cursor-pointer">连接参数</summary>
          <div className="mt-2 flex flex-wrap items-end gap-2">
        <Field label="Broker 地址"><input disabled={connected} value={url} onChange={e => setUrl(e.target.value)} placeholder="mqtt:// 或 mqtts://" className={`${inputClass} w-72`} /></Field>
        <Field label="协议版本"><select disabled={connected} value={version} onChange={e => setVersion(e.target.value)} className={inputClass}><option value="3.1">3.1</option><option value="3.1.1">3.1.1</option><option value="5.0">5.0</option></select></Field>
        <label className="flex h-9 items-center gap-1.5 px-1 text-xs text-zinc-600" title="关闭：断线即结束会话，按钮复位为可重连；开启：客户端持续自动重连，会话保持（5.0 默认开启）"><input disabled={connected} type="checkbox" checked={autoReconnectOn} onChange={e => setAutoReconnectOn(e.target.checked)} />自动重连</label>
        <label className="flex h-9 items-center gap-1.5 px-1 text-xs text-zinc-600" title={version === '5.0' ? 'Clean Start：勾选后首次连接清空服务端会话；不勾选则按会话过期时间恢复会话' : 'Clean Session：勾选后不保留持久会话与离线消息，不勾选则由 Broker 保留订阅与离线消息'}><input disabled={connected} type="checkbox" checked={cleanStart} onChange={e => setCleanStart(e.target.checked)} />{version === '5.0' ? 'Clean Start' : 'Clean Session'}</label>
        <Field label="心跳(s)"><input disabled={connected} type="number" min={1} max={MQTT_MAX_KEEP_ALIVE} value={keepAlive} onChange={e => setKeepAlive(e.target.value)} className={`${inputClass} w-20`} /></Field>
        {version === '5.0' && <Field label="会话过期(s)"><input disabled={connected} type="number" min={0} max={MQTT_NEVER_EXPIRE} value={sessionExpiryInterval} onChange={e => setSessionExpiryInterval(e.target.value)} title="0：连接关闭即结束会话；4294967295：永不过期" className={`${inputClass} w-32`} /></Field>}
        <Field label="Client ID"><input disabled={connected} value={clientId} onChange={e => setClientId(e.target.value)} className={`${inputClass} w-40`} /></Field>
        <Field label="用户名"><input disabled={connected} value={username} onChange={e => setUsername(e.target.value)} className={`${inputClass} w-32`} /></Field>
        <Field label="密码"><input disabled={connected} type="password" value={password} onChange={e => setPassword(e.target.value)} className={`${inputClass} w-32`} /></Field>
        <label className="flex h-9 items-center gap-1.5 px-1 text-xs text-zinc-600"><input disabled={connected} type="checkbox" checked={skipTlsVerify} onChange={e => setSkipTlsVerify(e.target.checked)} />跳过 TLS 校验</label>
      <details className="mt-3 text-xs text-zinc-600">
        <summary className="cursor-pointer">遗嘱消息（可选）</summary>
        <div className="mt-2 flex flex-wrap items-end gap-2">
          <label className="flex h-9 items-center gap-1.5 px-1"><input disabled={connected} type="checkbox" checked={willEnabled} onChange={e => setWillEnabled(e.target.checked)} />启用</label>
          <Field label="遗嘱主题"><input disabled={connected || !willEnabled} value={willTopic} onChange={e => setWillTopic(e.target.value)} className={`${inputClass} w-56`} /></Field>
          <Field label="遗嘱 QoS"><select disabled={connected || !willEnabled} value={willQos} onChange={e => setWillQos(e.target.value)} className={inputClass}><option value="0">QoS 0</option><option value="1">QoS 1</option><option value="2">QoS 2</option></select></Field>
          <label className="flex h-9 items-center gap-1.5 px-1"><input disabled={connected || !willEnabled} type="checkbox" checked={willRetain} onChange={e => setWillRetain(e.target.checked)} />遗嘱 Retain</label>
          <Field label="遗嘱内容"><input disabled={connected || !willEnabled} value={willPayload} onChange={e => setWillPayload(e.target.value)} className={`${inputClass} w-72`} /></Field>
        </div>
      </details>
      <div className="mt-3"><ProxyFields state={proxyState} setters={proxySetters} disabled={connected} summary="启用代理（MQTT 经 CONNECT / SOCKS5 隧道）" /></div>
          </div>
        </details>
        <button onClick={connected ? disconnect : connect} className={primaryClass}>{connected ? '断开' : '连接'}</button>
      </div>
      {error && <div className="mt-2 text-xs text-red-700">{error}</div>}
    </section>

    <div className="flex min-h-0 flex-1 flex-col gap-3 lg:flex-row">
      <aside className="flex min-h-[150px] flex-col border border-zinc-200 bg-white lg:w-64 lg:flex-none">
        <div className="flex items-center justify-between border-b border-zinc-200 px-3 py-2 text-xs text-zinc-600"><span>订阅</span><button onClick={() => setSubscriptions([])} className="hover:text-zinc-900">清空</button></div>
        <div className="min-h-0 flex-1 overflow-auto p-2">{subscriptions.map(item => <div key={item.topic} className="mb-1 flex items-center justify-between rounded bg-zinc-100 px-2 py-1.5 text-xs"><span className="min-w-0 truncate">{item.topic}<span className="ml-2 text-zinc-500">QoS {item.qos}</span></span><button disabled={!connected} onClick={() => unsubscribe(item.topic)} className="ml-2 text-zinc-500 hover:text-red-700">×</button></div>)}{subscriptions.length === 0 && <span className="text-xs text-zinc-400">暂无订阅</span>}</div>
        <div className="border-t border-zinc-200 p-2"><input disabled={!connected} value={subscribeTopic} onChange={e => setSubscribeTopic(e.target.value)} onKeyDown={e => e.key === 'Enter' && subscribe()} placeholder="输入主题后订阅" className={`${inputClass} w-full text-xs`} /><div className="mt-2 flex gap-2"><select disabled={!connected} value={subscribeQos} onChange={e => setSubscribeQos(e.target.value)} className={`${inputClass} min-w-0 flex-1`}><option value="0">订阅 QoS 0</option><option value="1">订阅 QoS 1</option><option value="2">订阅 QoS 2</option></select><button disabled={!connected || !subscribeTopic.trim()} onClick={subscribe} className={primaryClass}>订阅</button></div></div>
      </aside>

      <section className="flex min-h-0 flex-1 flex-col overflow-hidden border border-zinc-200 bg-white">
        <div className="flex items-center justify-between border-b border-zinc-200 px-3 py-2 text-xs text-zinc-600"><span>消息 ({messages.length})</span><button onClick={clearMessages} className="hover:text-zinc-900">清空</button></div>
        {/* 状态条贴在消息区顶部：被动断开时参数区会自动展开、内容变高，
            放底部会被推出首屏，用户就看不到断开原因了。 */}
        <ConnectionStatus driver="mqtt" />
        <div className="min-h-[160px] flex-1 overflow-auto bg-zinc-950 p-3 font-mono text-xs leading-5 text-zinc-100">
          {messages.map(item => {
            const propsText = formatMqttProperties(item.properties)
            const payloadText = item.binary
              ? `base64: ${item.base64 ?? ''}`
              : item.payload ?? (item.connected ? `连接成功（MQTT ${item.version}）` : item.action ?? '')
            return <div key={item.id} className="mb-3 border-b border-zinc-800 pb-2 last:border-0">
              <div className="mb-1 flex flex-wrap gap-2 text-[11px] text-zinc-400">
                <span className={item.direction === 'out' ? 'text-sky-300' : 'text-emerald-300'}>{item.direction === 'out' ? '发送' : item.direction === 'in' ? '接收' : '系统'}</span>
                <span>{item.time}</span>
                {item.topic && <span className="text-amber-300">{item.topic}</span>}
                {item.qos !== undefined && <span>QoS {item.qos}</span>}
                {item.retain && <span>Retain</span>}
                {item.binary && <span className="text-amber-300">Binary {item.bytes ?? 0} B</span>}
              </div>
              <pre className="whitespace-pre-wrap break-all">{payloadText}</pre>
              {propsText && <pre className="mt-1 whitespace-pre-wrap break-all border-l-2 border-zinc-700 pl-2 text-[11px] text-zinc-400">{propsText}</pre>}
            </div>
          })}
          {messages.length === 0 && <span className="text-zinc-500">连接后等待消息</span>}
        </div>
        <div className="border-t border-zinc-200 p-2"><div className="mb-2 flex gap-2"><input disabled={!connected} value={publishTopic} onChange={e => setPublishTopic(e.target.value)} placeholder="主题" className={`${inputClass} min-w-0 flex-1`} /><select disabled={!connected} value={publishQos} onChange={e => setPublishQos(e.target.value)} className={inputClass}><option value="0">发布 QoS 0</option><option value="1">发布 QoS 1</option><option value="2">发布 QoS 2</option></select><label className="flex h-9 items-center gap-1 text-xs text-zinc-600"><input disabled={!connected} type="checkbox" checked={publishRetain} onChange={e => setPublishRetain(e.target.checked)} />发布 Retain</label><label className="flex h-9 items-center gap-1 text-xs text-zinc-600"><input disabled={!connected} type="checkbox" checked={publishBinary} onChange={e => setPublishBinary(e.target.checked)} />二进制</label></div>
          <div className="flex gap-2"><textarea disabled={!connected} value={payload} onChange={e => setPayload(e.target.value)} placeholder={publishBinary ? 'Base64 内容…' : '消息内容'} className="min-h-16 min-w-0 flex-1 resize-y rounded border border-zinc-300 p-2 font-mono text-sm" /><button disabled={!connected || !publishTopic.trim()} onClick={publish} className={`${primaryClass} self-end`}>发布</button></div>
          {version === '5.0' && <details className="mt-2 text-xs text-zinc-600">
            <summary className="cursor-pointer">MQTT 5.0 消息属性（可选）</summary>
            <div className="mt-2 flex flex-wrap items-end gap-2">
              <Field label="Content Type"><input disabled={!connected} value={propContentType} onChange={e => setPropContentType(e.target.value)} placeholder="application/json" className={`${inputClass} w-40`} /></Field>
              <Field label="Response Topic"><input disabled={!connected} value={propResponseTopic} onChange={e => setPropResponseTopic(e.target.value)} className={`${inputClass} w-40`} /></Field>
              <Field label="Correlation Data"><input disabled={!connected} value={propCorrelationData} onChange={e => setPropCorrelationData(e.target.value)} className={`${inputClass} w-36`} /></Field>
              <Field label="消息过期 (s)"><input disabled={!connected} type="number" min={0} value={propMessageExpiry} onChange={e => setPropMessageExpiry(e.target.value)} className={`${inputClass} w-28`} /></Field>
              <Field label="用户属性（每行 key: value）"><textarea disabled={!connected} value={propUserProperties} onChange={e => setPropUserProperties(e.target.value)} rows={1} spellCheck={false} placeholder="trace: abc" className="h-9 w-56 resize-none rounded border border-zinc-300 bg-white px-2 py-1 font-mono text-xs outline-none focus:border-teal-700 disabled:bg-zinc-100" /></Field>
            </div>
          </details>}
        </div>
      </section>
    </div>
  </div>
}

function Field({ label, children }: { label: string; children: React.ReactNode }) { return <label className="flex flex-col gap-1 text-xs text-zinc-500">{label}{children}</label> }
