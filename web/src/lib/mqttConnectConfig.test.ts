import { describe, expect, it } from 'vitest'
import {
  buildMqttConnectConfig,
  MQTT_MAX_KEEP_ALIVE,
  MQTT_NEVER_EXPIRE,
  type MqttConnectFields,
} from './mqttConnectConfig'

const fields: MqttConnectFields = {
  url: 'mqtt://127.0.0.1:1883',
  version: '3.1.1',
  clientId: 'webutils-client',
  username: 'user',
  password: 'secret',
  skipTlsVerify: false,
  autoReconnect: true,
  cleanStart: true,
  keepAlive: '30',
  sessionExpiryInterval: '120',
  willEnabled: false,
  willTopic: '',
  willPayload: '',
  willQos: '0',
  willRetain: false,
  proxy: undefined,
}

describe('buildMqttConnectConfig', () => {
  it('forwards cleanStart and keepAlive as typed values', () => {
    const cfg = buildMqttConnectConfig(fields)
    expect(cfg.cleanStart).toBe(true)
    expect(cfg.keepAlive).toBe(30)
    expect(cfg.willQos).toBe(0)
    expect(cfg).not.toHaveProperty('sessionExpiryInterval')
  })

  it('sends sessionExpiryInterval only for MQTT 5.0', () => {
    const cfg = buildMqttConnectConfig({ ...fields, version: '5.0', cleanStart: false, sessionExpiryInterval: '120' })
    expect(cfg.cleanStart).toBe(false)
    expect(cfg.sessionExpiryInterval).toBe(120)
    expect(buildMqttConnectConfig({ ...fields, version: '3.1', sessionExpiryInterval: '120' })).not.toHaveProperty('sessionExpiryInterval')
  })

  it('accepts the 5.0 never-expire sentinel and keepAlive upper bound', () => {
    const cfg = buildMqttConnectConfig({
      ...fields,
      version: '5.0',
      sessionExpiryInterval: String(MQTT_NEVER_EXPIRE),
      keepAlive: String(MQTT_MAX_KEEP_ALIVE),
    })
    expect(cfg.sessionExpiryInterval).toBe(4294967295)
    expect(cfg.keepAlive).toBe(3600)
  })
})
