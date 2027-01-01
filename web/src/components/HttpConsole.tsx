import { useState, type ClipboardEvent } from 'react'
import { useApp } from '../store'
import { parseRequestCommand } from '../lib/requestParser'
import { useSavedValue } from '../lib/savedSettings'
import { toProxyPayload } from '../lib/proxy'
import { buildMultipartFields, fileToBase64, type MultipartFieldPayload, type MultipartFieldRow } from '../lib/httpMultipart'
import {
  deleteRequest,
  formatMissingVariables,
  loadHttpCollections,
  newCollectionId,
  prepareHttpRequestDraft,
  saveHttpCollections,
  saveRequest,
  type HttpCollectionState,
  type HttpRequestDraft,
  type SavedHttpRequest,
} from '../lib/httpCollections'
import { ProxyFields, useProxyState } from './ProxyFields'
import HttpCollectionsPanel from './HttpCollectionsPanel'

const emptyRow = (): MultipartFieldRow => ({
  name: '', value: '', isFile: false, fileName: '', contentType: '', base64: '',
})

export default function HttpConsole() {
  const sendHttpRequest = useApp((s) => s.sendHttpRequest)
  const cancelHttpRequest = useApp((s) => s.cancelHttpRequest)
  const sending = useApp((s) => s.sending)

  const [method, setMethod] = useSavedValue('http.method', 'GET')
  const [url, setUrl] = useSavedValue('http.url', 'https://httpbin.org/get')
  const [headers, setHeaders] = useState('')
  const [body, setBody] = useState('')
  const [bodyMode, setBodyMode] = useState<'raw' | 'multipart'>('raw')
  const [multipartRows, setMultipartRows] = useState<MultipartFieldRow[]>([emptyRow()])
  const [formError, setFormError] = useState('')
  const [timeoutMs, setTimeoutMs] = useSavedValue('http.timeoutMs', '30000')
  const [followRedirects, setFollowRedirects] = useSavedValue('http.followRedirects', false)
  const [skipTlsVerify, setSkipTlsVerify] = useSavedValue('http.skipTlsVerify', false)
  const [stream, setStream] = useSavedValue('http.stream', false)
  const [proxyState, proxySetters] = useProxyState('http')
  const [collections, setCollections] = useState<HttpCollectionState>(() => loadHttpCollections())
  const [selectedRequestId, setSelectedRequestId] = useState<string | null>(null)
  const [requestName, setRequestName] = useState('')

  const handlePaste = (event: ClipboardEvent<HTMLDivElement>) => {
    const parsed = parseRequestCommand(event.clipboardData.getData('text'))
    if (!parsed) return
    event.preventDefault()
    setMethod(parsed.method)
    setUrl(parsed.url)
    setHeaders(parsed.headers)
    setBody(parsed.body)
    // 粘贴解析出的是原始请求体，切回 raw 模式避免被 multipart 忽略。
    setBodyMode('raw')
    setFormError('')
  }

  const updateRow = (index: number, patch: Partial<MultipartFieldRow>) => {
    setMultipartRows((rows) => rows.map((row, i) => (i === index ? { ...row, ...patch } : row)))
  }

  const currentDraft = (): HttpRequestDraft => ({
    method, url, headers, body, bodyMode, multipart: multipartRows,
    timeoutMs, followRedirects, skipTlsVerify, stream,
  })

  const applyDraft = (draft: HttpRequestDraft) => {
    setMethod(draft.method)
    setUrl(draft.url)
    setHeaders(draft.headers)
    setBody(draft.body)
    setBodyMode(draft.bodyMode)
    setMultipartRows(draft.multipart.length > 0 ? draft.multipart.map((row) => ({ ...row })) : [emptyRow()])
    setTimeoutMs(draft.timeoutMs)
    setFollowRedirects(draft.followRedirects)
    setSkipTlsVerify(draft.skipTlsVerify)
    setStream(draft.stream)
    setFormError('')
  }

  // updateCollections 先更新内存状态再写入 localStorage；存储不可用或超出配额时
  // 保留当前更改并提示用户，避免内容静默丢失。
  const updateCollections = (next: HttpCollectionState): boolean => {
    setCollections(next)
    if (saveHttpCollections(next)) return true
    setFormError('failed to save HTTP collections: browser storage unavailable or quota exceeded')
    return false
  }

  const selectRequest = (id: string | null) => {
    if (!id) {
      setSelectedRequestId(null)
      setRequestName('')
      setFormError('')
      return
    }
    const saved = collections.requests.find((item) => item.id === id)
    if (!saved) return
    setSelectedRequestId(saved.id)
    setRequestName(saved.name)
    applyDraft(saved)
  }

  const saveCurrentRequest = () => {
    const name = requestName.trim()
    if (!name) {
      setFormError('request name is required')
      return
    }
    const existing = selectedRequestId
      ? collections.requests.find((item) => item.id === selectedRequestId)
      : undefined
    const saved: SavedHttpRequest = {
      id: existing?.id ?? newCollectionId('req'),
      name,
      ...currentDraft(),
    }
    setFormError('')
    if (!updateCollections(saveRequest(collections, saved))) return
    setSelectedRequestId(saved.id)
    setRequestName(saved.name)
  }

  const deleteSelectedRequest = () => {
    if (!selectedRequestId) return
    setFormError('')
    updateCollections(deleteRequest(collections, selectedRequestId))
    setSelectedRequestId(null)
    setRequestName('')
  }

  const send = () => {
    if (sending) return
    // 只有选中环境时才做变量替换：未启用环境时保留 {{...}} 字面量，
    // 避免普通调试请求里的模板文本被误当作未定义变量拦截。
    const activeEnv = collections.environments.find((env) => env.id === collections.activeEnvironmentId)
    const resolved = prepareHttpRequestDraft(currentDraft(), activeEnv)
    if (resolved.missing.length > 0) {
      setFormError(`undefined variable: ${formatMissingVariables(resolved.missing)}`)
      return
    }
    const draft = resolved.draft
    if (!draft.url.trim()) return
    let multipart: MultipartFieldPayload[] | undefined
    if (draft.bodyMode === 'multipart') {
      const built = buildMultipartFields(draft.multipart)
      if (!built.ok) {
        setFormError(built.error)
        return
      }
      multipart = built.fields
    }
    setFormError('')
    void sendHttpRequest({
      method: draft.method, url: draft.url, headers: draft.headers, body: draft.body,
      multipart,
      timeoutMs: Number(draft.timeoutMs) || undefined,
      followRedirects: draft.followRedirects,
      skipTlsVerify: draft.skipTlsVerify,
      stream: draft.stream || undefined,
      proxy: toProxyPayload(proxyState),
    })
  }

  return (
    <div className="flex min-h-0 flex-[2] flex-col gap-3" onPaste={handlePaste}>
      <HttpCollectionsPanel
        collections={collections}
        selectedRequestId={selectedRequestId}
        requestName={requestName}
        onRequestNameChange={setRequestName}
        onCollectionsChange={updateCollections}
        onSelectRequest={selectRequest}
        onSaveRequest={saveCurrentRequest}
        onDeleteRequest={deleteSelectedRequest}
        onNewRequest={() => selectRequest(null)}
      />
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
        <label className="flex items-center gap-1.5" title="响应到达时先展示状态与响应头，再随下载逐步显示内容">
          <input type="checkbox" checked={stream} onChange={(e) => setStream(e.target.checked)} />
          流式查看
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
          <div className="mb-1 flex items-center gap-2 text-xs text-zinc-500">
            <span>Body</span>
            <div className="flex overflow-hidden rounded border border-zinc-300">
              {([['raw', 'Raw'], ['multipart', 'Multipart']] as const).map(([mode, label]) => (
                <button
                  key={mode}
                  type="button"
                  onClick={() => { setBodyMode(mode); setFormError('') }}
                  className={`px-2 py-0.5 text-xs ${bodyMode === mode ? 'bg-teal-700 text-white' : 'bg-white text-zinc-600 hover:bg-zinc-50'}`}
                >
                  {label}
                </button>
              ))}
            </div>
            {bodyMode === 'multipart' && (
              <span className="text-zinc-400">Content-Type 由驱动自动生成（form-data + boundary）</span>
            )}
          </div>
          {bodyMode === 'raw' ? (
            <textarea
              value={body}
              onChange={(e) => setBody(e.target.value)}
              placeholder='{"key": "value"}'
              className="min-h-24 w-full flex-1 resize-y rounded-md border border-zinc-300 px-2 py-1.5 font-mono text-xs outline-none focus:border-teal-600"
            />
          ) : (
            <div className="flex min-h-24 flex-1 flex-col gap-2 overflow-auto rounded-md border border-zinc-300 p-2">
              {multipartRows.map((row, index) => (
                <div key={index} className="flex items-center gap-1.5">
                  <input
                    value={row.name}
                    onChange={(e) => updateRow(index, { name: e.target.value })}
                    placeholder="字段名"
                    className="h-8 w-28 rounded border border-zinc-300 px-2 font-mono text-xs outline-none focus:border-teal-600"
                  />
                  <select
                    value={row.isFile ? 'file' : 'text'}
                    onChange={(e) => updateRow(index, {
                      isFile: e.target.value === 'file', value: '', fileName: '', contentType: '', base64: '',
                    })}
                    className="h-8 rounded border border-zinc-300 bg-white px-1 text-xs"
                  >
                    <option value="text">文本</option>
                    <option value="file">文件</option>
                  </select>
                  {row.isFile ? (
                    <>
                      <label className="flex h-8 cursor-pointer items-center rounded border border-zinc-300 bg-white px-2 text-xs text-zinc-700 hover:bg-zinc-50">
                        选择文件
                        <input
                          type="file"
                          className="hidden"
                          onChange={async (e) => {
                            const file = e.target.files?.[0]
                            e.target.value = ''
                            if (!file) return
                            try {
                              updateRow(index, { fileName: file.name, base64: await fileToBase64(file) })
                            } catch {
                              setFormError('failed to read file')
                            }
                          }}
                        />
                      </label>
                      <span className="min-w-0 flex-1 truncate text-xs text-zinc-600">{row.fileName || '未选择文件'}</span>
                      <input
                        value={row.contentType}
                        onChange={(e) => updateRow(index, { contentType: e.target.value })}
                        placeholder="Content-Type（可选）"
                        className="h-8 w-40 rounded border border-zinc-300 px-2 font-mono text-xs outline-none focus:border-teal-600"
                      />
                    </>
                  ) : (
                    <input
                      value={row.value}
                      onChange={(e) => updateRow(index, { value: e.target.value })}
                      placeholder="字段值"
                      className="h-8 min-w-0 flex-1 rounded border border-zinc-300 px-2 font-mono text-xs outline-none focus:border-teal-600"
                    />
                  )}
                  <button
                    type="button"
                    onClick={() => setMultipartRows((rows) => rows.length > 1 ? rows.filter((_, i) => i !== index) : [emptyRow()])}
                    className="px-1 text-zinc-400 hover:text-red-700"
                    title="删除字段"
                  >
                    ×
                  </button>
                </div>
              ))}
              <button
                type="button"
                onClick={() => setMultipartRows((rows) => [...rows, emptyRow()])}
                className="self-start rounded border border-zinc-300 bg-white px-2 py-1 text-xs text-zinc-700 hover:bg-zinc-50"
              >
                添加字段
              </button>
            </div>
          )}
          {formError && <div className="mt-1 text-xs text-red-700">{formError}</div>}
        </div>
      </div>
    </div>
  )
}
