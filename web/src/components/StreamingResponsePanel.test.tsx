// @vitest-environment happy-dom
// 流式响应面板组件测试：进行中展示状态、Headers、字节数与预览文本。
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { MAX_HTTP_STREAM_PREVIEW_CHARS, type HttpStreamingState } from '../lib/eventReducer'
import StreamingResponsePanel from './StreamingResponsePanel'

const reactGlobal = globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
reactGlobal.IS_REACT_ACT_ENVIRONMENT = true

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

function makeStreaming(overrides: Partial<HttpStreamingState> = {}): HttpStreamingState {
  return {
    status: 200,
    statusText: '200 OK',
    headers: { 'Content-Type': ['text/plain'] },
    finalUrl: 'https://example.com/stream',
    text: 'partial body',
    bytes: 12,
    previewTruncated: false,
    ...overrides,
  }
}

describe('StreamingResponsePanel', () => {
  it('renders status, headers, received bytes and preview text', () => {
    act(() => {
      root.render(<StreamingResponsePanel streaming={makeStreaming()} />)
    })
    expect(container.textContent).toContain('200')
    expect(container.textContent).toContain('200 OK')
    expect(container.textContent).toContain('流式接收中…')
    expect(container.textContent).toContain('12 B')
    expect(container.textContent).toContain('Content-Type: text/plain')
    expect(container.textContent).toContain('https://example.com/stream')
    expect(container.textContent).toContain('partial body')
    expect(container.textContent).not.toContain('仅预览前')
  })

  it('notes when the streaming preview is truncated', () => {
    act(() => {
      root.render(
        <StreamingResponsePanel
          streaming={makeStreaming({
            text: 'x'.repeat(16), bytes: MAX_HTTP_STREAM_PREVIEW_CHARS + 16, previewTruncated: true,
          })}
        />,
      )
    })
    expect(container.textContent).toContain('仅预览前 128.0 KB')
  })
})
