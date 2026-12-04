import { useMemo, useState } from 'react'
import type { SshCommandRecord } from '../lib/sshHistory'

export default function SshCommandHistory({
  records,
  onDelete,
  onDeleteTarget,
}: {
  records: SshCommandRecord[]
  onDelete: (ids: Set<string>) => void
  onDeleteTarget: (targetKey: string) => void
}) {
  const [targetKey, setTargetKey] = useState('all')
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const targets = useMemo(() => [...new Map(records.map((record) => [record.targetKey, record.targetLabel])).entries()], [records])
  const visible = records.filter((record) => (targetKey === 'all' || record.targetKey === targetKey)
    && record.command.toLowerCase().includes(query.trim().toLowerCase()))
  const allVisibleSelected = visible.length > 0 && visible.every((record) => selected.has(record.id))

  const toggleVisible = () => {
    setSelected((current) => {
      const next = new Set(current)
      for (const record of visible) {
        if (allVisibleSelected) next.delete(record.id)
        else next.add(record.id)
      }
      return next
    })
  }
  const deleteSelected = () => {
    const ids = new Set(selected)
    onDelete(ids)
    setSelected(new Set())
  }
  const deleteTarget = () => {
    if (targetKey === 'all') return
    const label = targets.find(([key]) => key === targetKey)?.[1]
    if (!label || !window.confirm(`删除 ${label} 的全部本地命令历史？`)) return
    onDeleteTarget(targetKey)
    setSelected(new Set())
    setTargetKey('all')
  }

  return <aside className="flex min-h-0 max-h-[45%] flex-col border border-zinc-200 bg-white lg:max-h-none lg:w-[360px] lg:flex-none">
    <div className="flex items-center justify-between border-b border-zinc-200 px-3 py-2 text-xs text-zinc-600">
      <span>命令历史 ({records.length})</span>
      <button disabled={selected.size === 0} onClick={deleteSelected} className="text-red-700 disabled:text-zinc-400">删除所选 ({selected.size})</button>
    </div>
    <div className="flex flex-wrap gap-2 border-b border-zinc-200 p-2">
      <select aria-label="历史目标" value={targetKey} onChange={(event) => { setTargetKey(event.target.value); setSelected(new Set()) }} className="h-8 min-w-0 flex-1 rounded border border-zinc-300 bg-white px-2 text-xs">
        <option value="all">全部主机</option>
        {targets.map(([key, label]) => <option key={key} value={key}>{label}</option>)}
      </select>
      <button disabled={targetKey === 'all'} onClick={deleteTarget} title="删除该主机的全部历史" aria-label="删除该主机的全部历史" className="h-8 rounded border border-zinc-300 px-2 text-xs text-red-700 disabled:text-zinc-400">删除主机</button>
      <input value={query} onChange={(event) => { setQuery(event.target.value); setSelected(new Set()) }} placeholder="搜索命令" aria-label="搜索命令" className="h-8 w-full rounded border border-zinc-300 px-2 text-xs" />
      <label className="flex items-center gap-1.5 text-xs text-zinc-500">
        <input type="checkbox" checked={allVisibleSelected} onChange={toggleVisible} />
        选择当前结果 ({visible.length})
      </label>
    </div>
    <div className="min-h-0 flex-1 overflow-auto">
      {visible.map((record) => <label key={record.id} className="flex gap-2 border-b border-zinc-100 px-3 py-2 last:border-0 hover:bg-zinc-50">
        <input type="checkbox" checked={selected.has(record.id)} onChange={(event) => setSelected((current) => {
          const next = new Set(current)
          if (event.target.checked) next.add(record.id)
          else next.delete(record.id)
          return next
        })} />
        <span className="min-w-0 flex-1">
          {targetKey === 'all' && <span className="block truncate text-[10px] text-zinc-400">{record.targetLabel}</span>}
          <code className="block whitespace-pre-wrap break-all font-mono text-xs text-zinc-800">{record.command}</code>
          {record.hostFingerprint && <span className="mt-1 block truncate text-[10px] text-zinc-400">Host key {record.hostFingerprint}</span>}
          <time className="mt-1 block text-[10px] text-zinc-400">{new Date(record.createdAt).toLocaleString()}</time>
        </span>
      </label>)}
      {visible.length === 0 && <div className="p-3 text-xs text-zinc-400">暂无命令历史</div>}
    </div>
  </aside>
}
