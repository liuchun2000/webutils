// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  HTTP_COLLECTIONS_STORAGE_KEY,
  addEnvironment,
  applyHttpVariables,
  deleteEnvironment,
  deleteRequest,
  emptyHttpCollectionState,
  environmentVariables,
  formatMissingVariables,
  loadHttpCollections,
  parseHttpCollectionState,
  prepareHttpRequestDraft,
  resolveHttpRequestDraft,
  saveHttpCollections,
  saveRequest,
  setActiveEnvironment,
  updateEnvironment,
  type HttpCollectionState,
  type HttpRequestDraft,
} from './httpCollections'

const baseDraft: HttpRequestDraft = {
  method: 'POST',
  url: 'https://{{host}}/users/{{id}}',
  headers: 'Authorization: Bearer {{token}}\nX-Host: {{host}}',
  body: '{"id":"{{id}}","raw":"{{literal}}"}',
  bodyMode: 'raw',
  multipart: [],
  timeoutMs: '30000',
  followRedirects: false,
  skipTlsVerify: false,
  stream: false,
}

beforeEach(() => {
  localStorage.clear()
})

describe('applyHttpVariables', () => {
  it('replaces named variables and allows whitespace inside braces', () => {
    const result = applyHttpVariables('https://{{ host }}/v1/{{path}}?sig={{token}}', {
      host: 'api.example.com', path: 'users', token: 'a$b',
    })
    expect(result.text).toBe('https://api.example.com/v1/users?sig=a$b')
    expect(result.missing).toEqual([])
  })

  it('keeps undefined variables and reports each missing name once', () => {
    const result = applyHttpVariables('{{a}} {{b}} {{a}} {{c}}', { a: '1' })
    expect(result.text).toBe('1 {{b}} 1 {{c}}')
    expect(result.missing).toEqual(['b', 'c'])
    expect(formatMissingVariables(result.missing)).toBe('{{b}}, {{c}}')
  })

  it('ignores empty braces and whitespace-only names', () => {
    const result = applyHttpVariables('{{}} {{ }} {{x}}', { x: 'ok' })
    expect(result.text).toBe('{{}} {{ }} ok')
    expect(result.missing).toEqual([])
  })
})

describe('environmentVariables', () => {
  it('skips blank keys, trims keys and lets later duplicates win', () => {
    expect(environmentVariables(undefined)).toEqual({})
    expect(environmentVariables({
      id: 'env-1', name: 'dev',
      variables: [
        { key: ' host ', value: 'one' },
        { key: '', value: 'ignored' },
        { key: '  ', value: 'ignored' },
        { key: 'host', value: 'two' },
        { key: 'token', value: 't' },
      ],
    })).toEqual({ host: 'two', token: 't' })
  })
})

describe('resolveHttpRequestDraft', () => {
  it('resolves URL, headers, body and multipart text fields without touching file content', () => {
    const draft: HttpRequestDraft = {
      ...baseDraft,
      bodyMode: 'multipart',
      multipart: [
        { name: 'user_{{id}}', value: '{{host}}', isFile: false, fileName: '', contentType: '', base64: '' },
        {
          name: 'file_{{id}}', value: '', isFile: true, fileName: '{{id}}.bin',
          contentType: 'application/{{host}}', base64: '{{keep}}',
        },
      ],
    }
    const { draft: resolved, missing } = resolveHttpRequestDraft(draft, {
      host: 'example.com', id: '42', token: 'secret', literal: 'value',
    })
    expect(missing).toEqual([])
    expect(resolved.url).toBe('https://example.com/users/42')
    expect(resolved.headers).toContain('Bearer secret')
    expect(resolved.body).toBe('{"id":"42","raw":"value"}')
    expect(resolved.multipart[0]).toMatchObject({ name: 'user_42', value: 'example.com' })
    // 文件字段的文件名与 Base64 内容不做模板替换，避免破坏二进制数据。
    expect(resolved.multipart[1]).toMatchObject({
      name: 'file_42', fileName: '{{id}}.bin', contentType: 'application/example.com', base64: '{{keep}}',
    })
    expect(draft.url).toBe(baseDraft.url)
  })

  it('aggregates missing variables across all fields', () => {
    const { missing, draft: resolved } = resolveHttpRequestDraft(baseDraft, { host: 'example.com' })
    expect(missing).toEqual(['id', 'token', 'literal'])
    expect(resolved.url).toBe('https://example.com/users/{{id}}')
  })

  it('keeps variables literal when no environment is selected', () => {
    const result = prepareHttpRequestDraft(baseDraft, undefined)
    expect(result.missing).toEqual([])
    expect(result.draft).toBe(baseDraft)
    expect(result.draft.url).toBe('https://{{host}}/users/{{id}}')

    const withEnv = prepareHttpRequestDraft(baseDraft, {
      id: 'env-1', name: 'dev', variables: [{ key: 'host', value: 'example.com' }],
    })
    expect(withEnv.missing).toEqual(['id', 'token', 'literal'])
    expect(withEnv.draft.url).toBe('https://example.com/users/{{id}}')
  })
})

describe('parseHttpCollectionState', () => {
  it('returns an empty state for malformed or unsupported data', () => {
    expect(parseHttpCollectionState(null)).toEqual(emptyHttpCollectionState())
    expect(parseHttpCollectionState('bad')).toEqual(emptyHttpCollectionState())
    expect(parseHttpCollectionState({ version: 2, requests: [], environments: [] })).toEqual(emptyHttpCollectionState())
  })

  it('normalizes saved requests and drops an unknown active environment', () => {
    const parsed = parseHttpCollectionState({
      version: 1,
      requests: [{
        id: 'req-1', name: 'Get user', method: 'GET', url: 'https://example.com/{{id}}',
        timeoutMs: 5000,
        multipart: [{ name: 'a', value: 'b', isFile: false }],
      }],
      environments: [{ id: 'env-1', name: 'dev', variables: [{ key: 'id', value: '1' }] }],
      activeEnvironmentId: 'env-missing',
    })
    expect(parsed.activeEnvironmentId).toBeNull()
    expect(parsed.requests[0]).toMatchObject({
      id: 'req-1', name: 'Get user', method: 'GET', timeoutMs: '5000',
      bodyMode: 'raw', followRedirects: false, skipTlsVerify: false, stream: false,
    })
    expect(parsed.requests[0].multipart).toEqual([
      { name: 'a', value: 'b', isFile: false, fileName: '', contentType: '', base64: '' },
    ])
    expect(parsed.environments[0]).toEqual({
      id: 'env-1', name: 'dev', variables: [{ key: 'id', value: '1' }],
    })
  })
})

describe('collection storage and mutations', () => {
  it('round-trips through localStorage and falls back when content is corrupt', () => {
    const state: HttpCollectionState = {
      version: 1,
      requests: [{
        id: 'req-1', name: 'demo', ...baseDraft, bodyMode: 'raw',
      }],
      environments: [{ id: 'env-1', name: 'dev', variables: [{ key: 'host', value: 'example.com' }] }],
      activeEnvironmentId: 'env-1',
    }
    expect(saveHttpCollections(state)).toBe(true)
    expect(loadHttpCollections()).toEqual(state)

    localStorage.setItem(HTTP_COLLECTIONS_STORAGE_KEY, '{broken json')
    expect(loadHttpCollections()).toEqual(emptyHttpCollectionState())
  })

  it('returns false when localStorage rejects writes', () => {
    const spy = vi.spyOn(localStorage, 'setItem').mockImplementation(() => {
      throw new DOMException('quota', 'QuotaExceededError')
    })
    try {
      expect(saveHttpCollections(emptyHttpCollectionState())).toBe(false)
    } finally {
      spy.mockRestore()
    }
  })

  it('adds, updates, switches and deletes environments', () => {
    const added = addEnvironment(emptyHttpCollectionState(), '  dev  ')
    expect(added.environment.name).toBe('dev')
    expect(added.state.activeEnvironmentId).toBe(added.environment.id)

    const named = updateEnvironment(added.state, added.environment.id, {
      name: 'prod', variables: [{ key: 'host', value: 'prod.example.com' }],
    })
    expect(named.environments[0]).toMatchObject({
      name: 'prod', variables: [{ key: 'host', value: 'prod.example.com' }],
    })

    const second = addEnvironment(named, 'local')
    expect(second.state.activeEnvironmentId).toBe(added.environment.id)
    const switched = setActiveEnvironment(second.state, second.environment.id)
    expect(switched.activeEnvironmentId).toBe(second.environment.id)
    expect(setActiveEnvironment(second.state, 'env-unknown').activeEnvironmentId).toBeNull()

    const removed = deleteEnvironment(switched, second.environment.id)
    expect(removed.environments).toHaveLength(1)
    expect(removed.activeEnvironmentId).toBeNull()
  })

  it('upserts and deletes saved requests by id', () => {
    const base: HttpCollectionState = emptyHttpCollectionState()
    const first = { id: 'req-1', name: 'one', ...baseDraft }
    const created = saveRequest(base, first)
    expect(created.requests).toHaveLength(1)

    const updated = saveRequest(created, { ...first, name: 'renamed' })
    expect(updated.requests).toHaveLength(1)
    expect(updated.requests[0].name).toBe('renamed')

    const second = saveRequest(updated, { ...first, id: 'req-2', name: 'two' })
    expect(second.requests.map((item) => item.name)).toEqual(['renamed', 'two'])
    expect(deleteRequest(second, 'req-1').requests.map((item) => item.id)).toEqual(['req-2'])
  })
})
