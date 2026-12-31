import { useState, type ClipboardEvent } from 'react'
import { useApp } from '../store'
import { parseRequestCommand } from '../lib/requestParser'
import { useSavedValue } from '../lib/savedSettings'
import { toProxyPayload } from '../lib/proxy'
import { ProxyFields, useProxyState } from './ProxyFields'

export default function HttpConsole() {
  const sendHttpRequest = useApp((s) => s.sendHttpRequest)
  const cancelHttpRequest = useApp((s) => s.cancelHttpRequest)
  const sending = useApp((s) => s.sending)

  const [method, setMethod] = useSavedValue('http.method', 'GET')
  const [url, setUrl] = useSavedValue('http.url', 'https://httpbin.org/get')
  const [headers, setHeaders] = useState('')
  const [body, setBody] = useState('')
  const [timeoutMs, setTimeoutMs] = useSavedValue('http.timeoutMs', '30000')
  const [followRedirects, setFollowRedirects] = useSavedValue('http.followRedirects', false)
  const [skipTlsVerify, setSkipTlsVerify] = useSavedValue('http.skipTlsVerify', false)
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
    if (sending || !url.trim()) return
    void sendHttpRequest({
      method, url, headers, body,
      timeoutMs: Number(timeoutMs) || undefined,
      followRedirects,
      skipTlsVerify,
      proxy: toProxyPayload(proxyState),
    })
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
        {sending ? (
          <button
            onClick={() => void cancelHttpRequest()}
            className="rounded-md bg-zinc-700 px-4 py-1.5 text-sm font-medium text-white hover:bg-zinc-800"
          >
            取消
          </button>
        ) : (
          <button
            onClick={send}
            disabled={sending}
            className="rounded-md bg-teal-700 px-4 py-1.5 text-sm font-medium text-white hover:bg-teal-800 disabled:opacity-50"
          >
            发送
          </button>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-3 text-xs text-zinc-600">
        <label className="flex items-center gap-1.5">
          超时 (ms)
          <input
            type="number"
            min={1}
            value={timeoutMs}
            onChange={(e) => setTimeoutMs(e.target.value)}
            className="h-8 w-24 rounded border border-zinc-300 bg-white px-2 text-xs"
          />
        </label>
        <label className="flex items-center gap-1.5">
          <input type="checkbox" checked={followRedirects} onChange={(e) => setFollowRedirects(e.target.checked)} />
          跟随重定向
        </label>
        <label className="flex items-center gap-1.5">
          <input type="checkbox" checked={skipTlsVerify} onChange={(e) => setSkipTlsVerify(e.target.checked)} />
          跳过 TLS 校验
        </label>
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
