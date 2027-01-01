import { Suspense, useEffect, useState } from 'react'
import { useApp } from './store'
import StatusBar from './components/StatusBar'
import EventLog from './components/EventLog'
import ResponsePanel from './components/ResponsePanel'
import StreamingResponsePanel from './components/StreamingResponsePanel'
import { DRIVER_SPECS } from './drivers/registry'
import { clearSavedCredentials } from './lib/credentialStorage'

export default function App() {
  const [credentialNotice, setCredentialNotice] = useState('')
  const init = useApp((s) => s.init)
  const response = useApp((s) => s.lastResponse)
  const httpStreaming = useApp((s) => s.httpStreaming)
  const httpHistory = useApp((s) => s.httpHistory)
  const httpSelectedId = useApp((s) => s.httpSelectedId)
  const selectHttpResponse = useApp((s) => s.selectHttpResponse)
  const clearResponse = useApp((s) => s.clearResponse)
  const drivers = useApp((s) => s.drivers)
  const activeDriver = useApp((s) => s.activeDriver)
  const setActiveDriver = useApp((s) => s.setActiveDriver)
  const spec = DRIVER_SPECS[activeDriver]
  const Console = spec?.Console

  useEffect(() => {
    return init()
  }, [init])

  return (
    <div className="flex h-screen flex-col bg-zinc-50">
      <StatusBar />
      <div className="flex items-center gap-2 border-b border-zinc-200 bg-white px-4 py-2">
        <label htmlFor="driver" className="text-xs text-zinc-500">驱动</label>
        <select id="driver" value={activeDriver} onChange={e => setActiveDriver(e.target.value)} className="rounded border border-zinc-300 bg-white px-2 py-1.5 text-sm">
          {drivers.map(driver => <option key={driver} value={driver}>{DRIVER_SPECS[driver]?.label ?? driver.toUpperCase()}</option>)}
        </select>
        <div className="ml-auto flex items-center gap-2">
          {credentialNotice && <span className="text-xs text-teal-700">{credentialNotice}</span>}
          <button
            onClick={() => {
              const removed = clearSavedCredentials()
              setCredentialNotice(removed ? `已清除 ${removed} 项凭据` : '没有已保存的凭据')
            }}
            className="text-xs text-zinc-500 hover:text-zinc-800"
          >
            清除已保存凭据
          </button>
        </div>
      </div>
      <Suspense fallback={<div className="p-4 text-sm text-zinc-500">加载中…</div>}>
        {spec?.layout === 'mqtt' && Console && <main className="flex min-h-0 flex-1 flex-col p-4"><Console /></main>}
        {spec?.layout === 'http' && Console && <main className="flex min-h-0 flex-1 flex-col gap-4 p-4 lg:flex-row">
          <section className="flex min-h-0 flex-col lg:w-3/5">
            <h2 className="mb-2 text-sm font-medium text-zinc-700">HTTP / HTTPS 调试台</h2>
            <Console />
            <EventLog />
          </section>
          <section className="flex min-h-0 flex-col lg:w-2/5">
            {httpStreaming ? (
              <StreamingResponsePanel streaming={httpStreaming} />
            ) : response ? (
              <ResponsePanel
                resp={response}
                history={httpHistory}
                selectedId={httpSelectedId}
                onSelect={selectHttpResponse}
                onClear={clearResponse}
              />
            ) : <div className="flex min-h-0 flex-1 items-center justify-center border border-zinc-200 bg-white text-sm text-zinc-400">暂无响应</div>}
          </section>
        </main>}
        {spec?.layout === 'protocol' && Console && <main className="flex min-h-0 flex-1 flex-col p-4">
          <Console key={activeDriver} />
        </main>}
        {!spec && <main className="flex min-h-0 flex-1 items-center justify-center p-4 text-sm text-zinc-500">
          驱动 {activeDriver.toUpperCase()} 暂无前端面板，可通过 RPC 或 CLI 使用
        </main>}
      </Suspense>
    </div>
  )
}
