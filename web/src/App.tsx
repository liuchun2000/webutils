import { useEffect } from 'react'
import { useApp } from './store'
import StatusBar from './components/StatusBar'
import HttpConsole, { ResponsePanel } from './components/HttpConsole'
import EventLog from './components/EventLog'
import ProtocolConsole from './components/ProtocolConsole'
import MqttConsole from './components/MqttConsole'

export default function App() {
  const init = useApp((s) => s.init)
  const response = useApp((s) => s.lastResponse)
  const clearResponse = useApp((s) => s.clearResponse)
  const drivers = useApp((s) => s.drivers)
  const activeDriver = useApp((s) => s.activeDriver)
  const setActiveDriver = useApp((s) => s.setActiveDriver)

  useEffect(() => {
    return init()
  }, [init])

  return (
    <div className="flex h-screen flex-col bg-zinc-50">
      <StatusBar />
      <div className="flex items-center gap-2 border-b border-zinc-200 bg-white px-4 py-2">
        <label htmlFor="driver" className="text-xs text-zinc-500">驱动</label>
        <select id="driver" value={activeDriver} onChange={e => setActiveDriver(e.target.value)} className="rounded border border-zinc-300 bg-white px-2 py-1.5 text-sm">
          {drivers.map(driver => <option key={driver} value={driver}>{driver.toUpperCase()}</option>)}
        </select>
      </div>
      {activeDriver === 'mqtt' ? <main className="flex min-h-0 flex-1 flex-col p-4"><MqttConsole /></main> : activeDriver === 'http' ? <main className="flex min-h-0 flex-1 flex-col gap-4 p-4 lg:flex-row">
        <section className="flex min-h-0 flex-col lg:w-3/5">
          <h2 className="mb-2 text-sm font-medium text-zinc-700">HTTP / HTTPS 调试台</h2>
          <HttpConsole />
          <EventLog />
        </section>
        <section className="flex min-h-0 flex-col lg:w-2/5">
          {response ? <ResponsePanel resp={response} onClear={clearResponse} /> : <div className="flex min-h-0 flex-1 items-center justify-center border border-zinc-200 bg-white text-sm text-zinc-400">暂无响应</div>}
        </section>
      </main> : <main className="flex min-h-0 flex-1 flex-col p-4">
        <ProtocolConsole key={activeDriver} protocol={activeDriver as 'tcp' | 'udp' | 'ws' | 'ssh'} />
      </main>}
    </div>
  )
}
