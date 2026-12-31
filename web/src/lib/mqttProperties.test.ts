import { describe, expect, it } from 'vitest'
import {
  buildMqttPublishProperties,
  formatMqttProperties,
  parseUserPropertyLines,
} from './mqttProperties'

const emptyFields = {
  contentType: '', responseTopic: '', correlationData: '', messageExpiry: '', userProperties: '',
}

describe('parseUserPropertyLines', () => {
  it('keeps duplicate keys and trims whitespace while skipping malformed lines', () => {
    expect(parseUserPropertyLines(' trace : a \ntrace: b\n\nno-colon\n: bad\n key: v:1 ')).toEqual([
      { key: 'trace', value: 'a' },
      { key: 'trace', value: 'b' },
      { key: 'key', value: 'v:1' },
    ])
  })
})

describe('buildMqttPublishProperties', () => {
  it('returns no properties when all fields are blank', () => {
    expect(buildMqttPublishProperties(emptyFields)).toEqual({ ok: true })
  })

  it('builds only the filled fields and validates message expiry', () => {
    expect(buildMqttPublishProperties({
      contentType: ' text/plain ', responseTopic: '', correlationData: 'corr-1',
      messageExpiry: '30', userProperties: 'trace: a',
    })).toEqual({
      ok: true,
      properties: {
        contentType: 'text/plain',
        correlationData: 'corr-1',
        messageExpiry: 30,
        userProperties: [{ key: 'trace', value: 'a' }],
      },
    })
    for (const bad of ['-1', '1.5', 'abc', '4294967296']) {
      expect(buildMqttPublishProperties({ ...emptyFields, messageExpiry: bad }).ok).toBe(false)
    }
  })
})

describe('formatMqttProperties', () => {
  it('renders known fields and user properties line by line', () => {
    expect(formatMqttProperties({
      contentType: 'application/json',
      messageExpiry: 30,
      userProperties: [{ key: 'trace', value: 'a' }, { key: 'trace', value: 'b' }],
    })).toBe('contentType: application/json\nmessageExpiry: 30\nuserProperty: trace=a\nuserProperty: trace=b')
    expect(formatMqttProperties(undefined)).toBe('')
  })
})
