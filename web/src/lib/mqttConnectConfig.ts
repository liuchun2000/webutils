import type { ProxyConfig } from './proxy'

export const MQTT_MAX_KEEP_ALIVE = 3600
export const MQTT_NEVER_EXPIRE = 4294967295

export interface MqttConnectFields {
  url: string
  version: string
  clientId: string
  username: string
  password: string
  skipTlsVerify: boolean
  autoReconnect: boolean
  cleanStart: boolean
  keepAlive: string
  sessionExpiryInterval: string
  willEnabled: boolean
  willTopic: string
  willPayload: string
  willQos: string
  willRetain: boolean
  proxy: ProxyConfig | undefined
}

// 将 MQTT 表单值组装为 RPC session.create 的 config；
// sessionExpiryInterval 仅对 5.0 有意义，低版本不发送该字段。
export function buildMqttConnectConfig(f: MqttConnectFields) {
  return {
    url: f.url,
    version: f.version,
    clientId: f.clientId,
    username: f.username,
    password: f.password,
    skipTlsVerify: f.skipTlsVerify,
    autoReconnect: f.autoReconnect,
    cleanStart: f.cleanStart,
    keepAlive: Number(f.keepAlive),
    ...(f.version === '5.0' ? { sessionExpiryInterval: Number(f.sessionExpiryInterval) } : {}),
    willEnabled: f.willEnabled,
    willTopic: f.willTopic,
    willPayload: f.willPayload,
    willQos: Number(f.willQos),
    willRetain: f.willRetain,
    proxy: f.proxy,
  }
}
