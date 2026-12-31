// @vitest-environment happy-dom
// 响应面板组件测试：二进制响应默认 Hex 预览、文本/Hex 切换以及导出按钮。
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { HttpResponseData } from '../lib/eventReducer'
import ResponsePanel from './ResponsePanel'

const reactGlobal = globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
reactGlobal.IS_REACT_ACT_ENVIRONMENT = true

const PNG_BYTES = new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])
const PNG_BASE64 = 'iVBORw0KGgo='

function makeResponse(overrides: Partial<HttpResponseData> = {}): HttpResponseData {
  return {
    status: 200, statusText: '200 OK', headers: {}, body: '', durationMs: 12, ...overrides,
  }
}

let container: HTMLDivElement
let root: Root

beforeEach(() => {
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

describe('ResponsePanel', () => {
  it('renders binary bodies as Hex by default and switches to a lossy text view', () => {
    act(() => {
      root.render(
        <ResponsePanel
          resp={makeResponse({ binary: true, bodyBase64: PNG_BASE64, sizeBytes: PNG_BYTES.length })}
          onClear={() => {}}
        />,
      )
    })
    expect(container.textContent).toContain('二进制')
    expect(container.textContent).toContain('8 B')
    expect(container.textContent).toContain('00000000  89 50 4e 47 0d 0a 1a 0a')
    expect(container.textContent).not.toContain('可能有乱码')

    act(() => findButton('文本').click())
    expect(container.textContent).toContain('二进制内容按 UTF-8 解码可能有乱码')
    expect(container.textContent).not.toContain('00000000  89 50 4e 47')
  })

  it('resets the view to the default when a new response arrives', () => {
    act(() => {
      root.render(
        <ResponsePanel resp={makeResponse({ body: '{"a":1}' })} onClear={() => {}} />,
      )
    })
    expect(container.textContent).toContain('"a": 1')
    act(() => findButton('Hex').click())
    expect(container.textContent).toContain('00000000  7b 22 61 22 3a 31 7d')

    // 新的文本响应到达后回到文本视图，不保留上一份响应的 Hex 选择。
    act(() => {
      root.render(
        <ResponsePanel resp={makeResponse({ body: '{"b":2}' })} onClear={() => {}} />,
      )
    })
    expect(container.textContent).toContain('"b": 2')
    expect(container.textContent).not.toContain('00000000  7b')
  })

  it('shows response history and switches selection', () => {
    const first = makeResponse({ body: 'one', finalUrl: 'https://example.com/one' })
    const second = makeResponse({ body: 'two', finalUrl: 'https://example.com/two' })
    const history = [
      { id: 1, time: '12:00:00', method: 'GET', url: 'https://example.com/one', response: first },
      { id: 2, time: '12:00:01', method: 'POST', url: 'https://example.com/two', response: second },
    ]
    const onSelect = vi.fn()
    act(() => {
      root.render(
        <ResponsePanel
          resp={second}
          history={history}
          selectedId={2}
          onSelect={onSelect}
          onClear={() => {}}
        />,
      )
    })
    const select = container.querySelector('select') as HTMLSelectElement
    expect([...select.querySelectorAll('option')].map((option) => option.textContent))
      .toEqual(['2. 12:00:01 POST /two', '1. 12:00:00 GET /one'])
    act(() => {
      select.value = '1'
      select.dispatchEvent(new Event('change', { bubbles: true }))
    })
    expect(onSelect).toHaveBeenCalledWith(1)
  })

  it('compares the selected response with the previous history entry', () => {
    const baseResp = makeResponse({
      status: 200, statusText: 'OK', durationMs: 10, body: '{"a":1}', sizeBytes: 7,
      finalUrl: 'https://example.com/one',
      headers: { 'Content-Type': ['application/json'] },
    })
    const currentResp = makeResponse({
      status: 201, statusText: 'Created', durationMs: 20, body: '{"a":2}', sizeBytes: 7,
      finalUrl: 'https://example.com/two',
      headers: { 'Content-Type': ['application/json'], 'X-New': ['1'] },
    })
    const history = [
      { id: 1, time: '12:00:00', method: 'GET', url: 'https://example.com/one', response: baseResp },
      { id: 2, time: '12:00:01', method: 'POST', url: 'https://example.com/two', response: currentResp },
    ]
    act(() => {
      root.render(
        <ResponsePanel resp={currentResp} history={history} selectedId={2} onClear={() => {}} />,
      )
    })
    act(() => findButton('对比').click())
    expect(container.textContent).toContain('基准')
    expect(container.textContent).toContain('200 OK')
    expect(container.textContent).toContain('201 Created')
    expect(container.textContent).toContain('X-New')
    expect(container.textContent).toContain('"a": 1')
    expect(container.textContent).toContain('"a": 2')
    expect(container.textContent).toContain('退出对比')
  })

  it('exports the response body with the suggested filename', async () => {
    const origCreate = URL.createObjectURL
    const origRevoke = URL.revokeObjectURL
    const createObjectURL = vi.fn<(blob: Blob) => string>(() => 'blob:test')
    URL.createObjectURL = createObjectURL
    URL.revokeObjectURL = vi.fn()
    const clicked: { download: string }[] = []
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      clicked.push({ download: this.download })
    })
    try {
      act(() => {
        root.render(
          <ResponsePanel
            resp={makeResponse({
              binary: true,
              bodyBase64: PNG_BASE64,
              finalUrl: 'https://example.com/files/image',
              headers: { 'Content-Type': ['image/png'] },
            })}
            onClear={() => {}}
          />,
        )
      })
      act(() => findButton('导出 Body').click())
      expect(clicked).toEqual([{ download: 'image' }])
      expect(createObjectURL).toHaveBeenCalledTimes(1)
      const blob = createObjectURL.mock.calls[0][0] as Blob
      expect(blob.type).toBe('image/png')
      expect(Array.from(new Uint8Array(await blob.arrayBuffer()))).toEqual(Array.from(PNG_BYTES))
    } finally {
      URL.createObjectURL = origCreate
      URL.revokeObjectURL = origRevoke
      click.mockRestore()
    }
  })
})
