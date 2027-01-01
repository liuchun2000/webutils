// @vitest-environment happy-dom
// HTTP 控制台交互测试：请求集合保存/加载、环境变量替换与未定义变量拦截。
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { HTTP_COLLECTIONS_STORAGE_KEY, parseHttpCollectionState } from '../lib/httpCollections'

const hoisted = vi.hoisted(() => ({ calls: [] as unknown[] }))

vi.mock('../store', () => ({
  useApp: (selector: (state: {
    sendHttpRequest: (req: unknown) => Promise<void>
    cancelHttpRequest: () => Promise<void>
    sending: boolean
  }) => unknown) => selector({
    sendHttpRequest: async (req: unknown) => { hoisted.calls.push(req) },
    cancelHttpRequest: async () => {},
    sending: false,
  }),
}))

import HttpConsole from './HttpConsole'

const reactGlobal = globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
reactGlobal.IS_REACT_ACT_ENVIRONMENT = true

let container: HTMLDivElement
let root: Root

beforeEach(() => {
  localStorage.clear()
  hoisted.calls = []
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
})

afterEach(() => {
  act(() => root.unmount())
  container.remove()
})

function findButton(label: string): HTMLButtonElement {
  const button = [...container.querySelectorAll('button')].find((b) => b.textContent === label)
  if (!button) throw new Error(`button not found: ${label}`)
  return button
}

function findByPlaceholder(placeholder: string): HTMLInputElement | HTMLTextAreaElement {
  const input = [...container.querySelectorAll('input, textarea')]
    .find((el) => el.getAttribute('placeholder') === placeholder) as HTMLInputElement | HTMLTextAreaElement | undefined
  if (!input) throw new Error(`input not found: ${placeholder}`)
  return input
}

function selectByOption(text: string): HTMLSelectElement {
  const select = [...container.querySelectorAll('select')].find((s) => s.textContent?.includes(text))
  if (!select) throw new Error(`select not found: ${text}`)
  return select
}

function setFieldValue(input: HTMLInputElement | HTMLTextAreaElement, value: string) {
  const proto = input.tagName === 'TEXTAREA' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype
  const setter = Object.getOwnPropertyDescriptor(proto, 'value')?.set
  setter?.call(input, value)
  input.dispatchEvent(new Event('input', { bubbles: true }))
}

function setSelectValue(select: HTMLSelectElement, value: string) {
  select.value = value
  select.dispatchEvent(new Event('change', { bubbles: true }))
}

function clickStreamCheckbox() {
  const label = [...container.querySelectorAll('label')].find((l) => l.textContent?.includes('流式查看'))
  const checkbox = label?.querySelector('input[type="checkbox"]') as HTMLInputElement | undefined
  if (!checkbox) throw new Error('stream checkbox not found')
  checkbox.click()
}

function createEnvironmentWithVariable(key: string, value: string) {
  act(() => findButton('管理环境').click())
  act(() => findButton('新建环境').click())
  act(() => findButton('添加变量').click())
  act(() => setFieldValue(findByPlaceholder('变量名'), key))
  act(() => setFieldValue(findByPlaceholder('变量值'), value))
}

describe('HttpConsole collections and variables', () => {
  it('resolves active environment variables and sends the stream option', () => {
    act(() => root.render(<HttpConsole />))
    createEnvironmentWithVariable('host', 'api.example.com')
    act(() => setFieldValue(findByPlaceholder('https://example.com/path'), 'https://{{host}}/v1/items'))
    act(() => clickStreamCheckbox())
    act(() => findButton('发送').click())

    expect(hoisted.calls).toHaveLength(1)
    expect(hoisted.calls[0]).toMatchObject({
      method: 'GET',
      url: 'https://api.example.com/v1/items',
      stream: true,
      timeoutMs: 30000,
      followRedirects: false,
      skipTlsVerify: false,
    })
  })

  it('blocks sending when the active environment lacks a referenced variable', () => {
    act(() => root.render(<HttpConsole />))
    act(() => findButton('管理环境').click())
    act(() => findButton('新建环境').click())
    act(() => setFieldValue(findByPlaceholder('https://example.com/path'), 'https://{{missing}}/v1'))
    act(() => findButton('发送').click())

    expect(hoisted.calls).toHaveLength(0)
    expect(container.textContent).toContain('undefined variable: {{missing}}')
  })

  it('saves and loads requests, and keeps placeholders literal without an environment', () => {
    act(() => root.render(<HttpConsole />))
    const urlInput = findByPlaceholder('https://example.com/path')
    act(() => setFieldValue(urlInput, 'https://{{host}}/literal'))
    act(() => setFieldValue(findByPlaceholder('请求名称'), 'literal-template'))
    act(() => findButton('保存').click())

    const saved = parseHttpCollectionState(JSON.parse(localStorage.getItem(HTTP_COLLECTIONS_STORAGE_KEY) ?? 'null'))
    expect(saved.requests).toHaveLength(1)
    expect(saved.requests[0]).toMatchObject({
      name: 'literal-template', method: 'GET', url: 'https://{{host}}/literal',
    })

    // 改动当前表单后，从集合下拉重新加载应恢复已保存内容。
    act(() => setFieldValue(findByPlaceholder('https://example.com/path'), 'http://changed.example'))
    const requestSelect = selectByOption('— 未选择 —')
    act(() => setSelectValue(requestSelect, saved.requests[0].id))
    expect((findByPlaceholder('https://example.com/path') as HTMLInputElement).value).toBe('https://{{host}}/literal')

    // 未选择环境时模板占位符按字面量发送，不应被未定义变量拦截。
    act(() => findButton('发送').click())
    expect(hoisted.calls).toHaveLength(1)
    expect(hoisted.calls[0]).toMatchObject({ url: 'https://{{host}}/literal' })
  })
})
