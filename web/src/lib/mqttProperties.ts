// MQTT 5.0 消息属性的前端表单解析与展示辅助。
import type { MqttUserProperty } from './eventReducer'

export interface MqttPublishPropertyFields {
  contentType: string
  responseTopic: string
  correlationData: string
  messageExpiry: string
  userProperties: string
}

export type MqttPropertiesBuildResult =
  | { ok: true; properties?: Record<string, unknown> }
  | { ok: false; error: string }

// parseUserPropertyLines 解析「每行 key: value」的用户属性文本，保留重复键与原顺序。
// 空行与缺少冒号/键为空的非法行会被忽略。
export function parseUserPropertyLines(text: string): MqttUserProperty[] {
  const out: MqttUserProperty[] = []
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trim()
    if (!line) continue
    const idx = line.indexOf(':')
    if (idx <= 0) continue
    const key = line.slice(0, idx).trim()
    if (!key) continue
    out.push({ key, value: line.slice(idx + 1).trim() })
  }
  return out
}

const MAX_UINT32 = 4294967295

// buildMqttPublishProperties 组装发布消息的 properties；所有字段为空时返回 undefined，
// 让后端不必为「空 properties 对象」判断 MQTT 版本。
export function buildMqttPublishProperties(fields: MqttPublishPropertyFields): MqttPropertiesBuildResult {
  const properties: Record<string, unknown> = {}
  if (fields.contentType.trim()) properties.contentType = fields.contentType.trim()
  if (fields.responseTopic.trim()) properties.responseTopic = fields.responseTopic.trim()
  if (fields.correlationData.trim()) properties.correlationData = fields.correlationData.trim()
  if (fields.messageExpiry.trim()) {
    const expiry = Number(fields.messageExpiry)
    if (!Number.isInteger(expiry) || expiry < 0 || expiry > MAX_UINT32) {
      return { ok: false, error: 'messageExpiry must be a non-negative integer within uint32' }
    }
    properties.messageExpiry = expiry
  }
  const users = parseUserPropertyLines(fields.userProperties)
  if (users.length > 0) properties.userProperties = users
  return Object.keys(properties).length > 0 ? { ok: true, properties } : { ok: true }
}

const PROPERTY_ORDER = [
  'contentType', 'responseTopic', 'correlationData', 'messageExpiry', 'payloadFormat', 'subscriptionIdentifier',
]

// formatMqttProperties 把收到的 properties 格式化为逐行文本；重复用户属性逐条列出。
export function formatMqttProperties(properties?: Record<string, unknown>): string {
  if (!properties) return ''
  const lines: string[] = []
  for (const key of PROPERTY_ORDER) {
    const value = properties[key]
    if (value === undefined || value === null || value === '') continue
    lines.push(`${key}: ${String(value)}`)
  }
  const users = properties.userProperties
  if (Array.isArray(users)) {
    for (const item of users) {
      if (!item || typeof item !== 'object') continue
      const { key, value } = item as { key?: unknown; value?: unknown }
      lines.push(`userProperty: ${String(key ?? '')}=${String(value ?? '')}`)
    }
  }
  return lines.join('\n')
}
