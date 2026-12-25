// 各协议共用的代理表单：hook 负责持久化状态，组件负责渲染。
import { useSavedValue } from '../lib/savedSettings'
import type { ProxyFormState } from '../lib/proxy'

const inputClass = 'h-9 rounded border border-zinc-300 bg-white px-2 text-sm outline-none focus:border-teal-700'

export interface ProxySetters {
  setEnabled: (v: boolean) => void
  setType: (v: string) => void
  setHost: (v: string) => void
  setPort: (v: string) => void
  setUsername: (v: string) => void
  setPassword: (v: string) => void
}

// legacyFlat=true 时使用 SSH 的扁平存储键（ssh.proxyHost 等），否则使用 <prefix>.proxy.<field>。
// enabled 是代理生效开关：关闭时即使代理参数已填写也不走代理。
export function useProxyState(keyPrefix: string, legacyFlat = false): [ProxyFormState, ProxySetters] {
  const key = (name: string) => legacyFlat
    ? `${keyPrefix}.proxy${name[0].toUpperCase()}${name.slice(1)}`
    : `${keyPrefix}.proxy.${name}`
  const [enabled, setEnabled] = useSavedValue(key('enabled'), false)
  const [type, setType] = useSavedValue(key('type'), 'socks5h')
  const [host, setHost] = useSavedValue(key('host'), '')
  const [port, setPort] = useSavedValue(key('port'), '1080')
  const [username, setUsername] = useSavedValue(key('username'), '')
  const [password, setPassword] = useSavedValue(key('password'), '')
  return [
    { enabled, type, host, port, username, password },
    { setEnabled, setType, setHost, setPort, setUsername, setPassword },
  ]
}

export function ProxyFields({
  state, setters, disabled = false, summary = '代理（可选）',
}: {
  state: ProxyFormState
  setters: ProxySetters
  disabled?: boolean
  summary?: string
}) {
  return <div className="text-xs text-zinc-600">
    <label className="flex h-9 items-center gap-1.5 px-1">
      <input type="checkbox" checked={state.enabled} onChange={e => setters.setEnabled(e.target.checked)} disabled={disabled} />
      {summary}
    </label>
    {state.enabled && <div className="mt-1 flex flex-wrap items-end gap-2">
      <Field label="类型"><select disabled={disabled} value={state.type} onChange={e => setters.setType(e.target.value)} className={inputClass}>
        <option value="socks5h">SOCKS5（代理解析域名）</option>
        <option value="socks5">SOCKS5（本地解析）</option>
        <option value="http">HTTP CONNECT</option>
        <option value="https">HTTPS CONNECT</option>
      </select></Field>
      <Field label="代理主机"><input disabled={disabled} value={state.host} onChange={e => setters.setHost(e.target.value)} placeholder="127.0.0.1" className={inputClass} /></Field>
      <Field label="端口"><input disabled={disabled} type="number" min="1" max="65535" value={state.port} onChange={e => setters.setPort(e.target.value)} className={`${inputClass} w-24`} /></Field>
      <Field label="用户名"><input disabled={disabled} value={state.username} onChange={e => setters.setUsername(e.target.value)} className={`${inputClass} w-28`} /></Field>
      <Field label="密码"><input disabled={disabled} type="password" value={state.password} onChange={e => setters.setPassword(e.target.value)} className={`${inputClass} w-32`} /></Field>
    </div>}
  </div>
}

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return <label className="flex flex-col gap-1 text-xs text-zinc-500">{label}{children}</label>
}
