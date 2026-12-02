import { useState, type ClipboardEvent } from 'react'
import { useApp } from '../store'
import { parseRequestCommand } from '../lib/requestParser'
import { useSavedValue } from '../lib/savedSettings'
import { toProxyPayload } from '../lib/proxy'
import { ProxyFields, useProxyState } from './ProxyFields'

export default function HttpConsole() {
  const sendHttpRequest = useApp((s) => s.sendHttpRequest)
  const sending = useApp((s) => s.sending)

  const [method, setMethod] = useSavedValue('http.method', 'GET')
  const [url, setUrl] = useSavedValue('http.url', 'https://httpbin.org/get')
  const [headers, setHeaders] = useState('')
  const [body, setBody] = useState('')
  const [proxyState, proxySetters] = useProxyState('http')

  const handlePaste = (event: ClipboardEvent<HTMLDivElement>) => {
    const parsed = parseRequestCommand(event.clipboardData.getData('text'))
    if (!parsed) return
    event.preventDefault()
    setMethod(parsed.method)
    setUrl(parsed.url)
    setHeaders(parsed.headers)
    setBody(parsed.body)
  }

  const send = () => {
    if (!url.trim()) return
    void sendHttpRequest({ method, url, headers, body, proxy: toProxyPayload(proxyState) })
  }

  return (
    <div className="flex min-h-0 flex-[2] flex-col gap-3" onPaste={handlePaste}>
      <div className="flex gap-2">
        <select
          value={method}
          onChange={(e) => setMethod(e.target.value)}
          className="rounded-md border border-zinc-300 bg-white px-2 py-1.5 text-sm font-medium"
        >
          {['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS'].map((m) => (
            <option key={m}>{m}</option>
          ))}
        </select>
        <input
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          onKeyDown={(e) => e.key === 'Enter' && send()}
          placeholder="https://example.com/path"
          className="flex-1 rounded-md border border-zinc-300 px-3 py-1.5 text-sm outline-none focus:border-teal-600"
        />
        <button
          onClick={send}
          disabled={sending}
          className="rounded-md bg-teal-700 px-4 py-1.5 text-sm font-medium text-white hover:bg-teal-800 disabled:opacity-50"
        >
          {sending ? '发送中…' : '发送'}
        </button>
      </div>

      <ProxyFields state={proxyState} setters={proxySetters} summary="启用代理（HTTP CONNECT / SOCKS5）" />

      <div className="grid min-h-0 flex-1 grid-cols-2 gap-3">
        <div className="flex min-h-0 flex-col">
          <label className="mb-1 block text-xs text-zinc-500">Headers（每行 key: value）</label>
          <textarea
            value={headers}
            onChange={(e) => setHeaders(e.target.value)}
            placeholder={'Authorization: Bearer xxx'}
            className="min-h-24 w-full flex-1 resize-y rounded-md border border-zinc-300 px-2 py-1.5 font-mono text-xs outline-none focus:border-teal-600"
          />
        </div>
        <div className="flex min-h-0 flex-col">
          <label className="mb-1 block text-xs text-zinc-500">Body</label>
          <textarea
            value={body}
            onChange={(e) => setBody(e.target.value)}
            placeholder='{"key": "value"}'
            className="min-h-24 w-full flex-1 resize-y rounded-md border border-zinc-300 px-2 py-1.5 font-mono text-xs outline-none focus:border-teal-600"
          />
        </div>
      </div>
    </div>
  )
}

export function ResponsePanel({
  resp,
  onClear,
}: {
  resp: NonNullable<ReturnType<typeof useApp.getState>['lastResponse']>
  onClear: () => void
}) {
  const statusColor =
    resp.status < 400 ? 'text-green-700' : resp.status < 500 ? 'text-amber-700' : 'text-red-700'
  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg border border-zinc-200 bg-white">
      <div className="flex items-center gap-3 border-b border-zinc-200 px-3 py-2 text-sm">
        <span className={`font-semibold ${statusColor}`}>{resp.status}</span>
        <span className="text-zinc-500">{resp.statusText}</span>
        <span className="ml-auto text-xs text-zinc-400">{resp.durationMs} ms</span>
        <button onClick={onClear} className="text-xs text-zinc-400 hover:text-zinc-600">
          清空
        </button>
      </div>
      <div className="min-h-0 flex-1 overflow-auto px-3 py-2">
        <div className="mb-2 text-xs text-zinc-500">Headers</div>
        <pre className="mb-3 whitespace-pre-wrap font-mono text-xs text-zinc-600">
          {Object.entries(resp.headers)
            .map(([k, v]) => `${k}: ${v}`)
            .join('\n')}
        </pre>
        <div className="mb-1 text-xs text-zinc-500">Body</div>
        <pre className="whitespace-pre-wrap font-mono text-xs text-zinc-800">
          {formatBody(resp.body)}
        </pre>
      </div>
    </div>
  )
}

function formatBody(body: string): string {
  try {
    return JSON.stringify(JSON.parse(body), null, 2)
  } catch {
    return body
  }
}
