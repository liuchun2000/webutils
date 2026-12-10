import { useEffect, useMemo, useRef, useState } from 'react'
import type { SshConnectionRecord } from '../lib/sshConnectionHistory'

export default function SshConnectionHistory({
  records,
  disabled = false,
  onSelect,
  onUpdateNote,
  onDelete,
  onClear,
}: {
  records: SshConnectionRecord[]
  disabled?: boolean
  onSelect: (record: SshConnectionRecord) => void
  onUpdateNote: (id: string, note: string) => void
  onDelete: (id: string) => void
  onClear: () => void
}) {
  const [query, setQuery] = useState('')
  const [open, setOpen] = useState(false)
  const [editingId, setEditingId] = useState<string | null>(null)
  const [draftNote, setDraftNote] = useState('')
  const rootRef = useRef<HTMLDivElement>(null)
  const visible = useMemo(() => {
    const keyword = query.trim().toLowerCase()
    return records.filter((record) => !keyword
      || `${record.username}@${record.host}:${record.port} ${record.note}`.toLowerCase().includes(keyword)).slice(0, 10)
  }, [query, records])

  useEffect(() => {
    const closeOnOutsideClick = (event: PointerEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) setOpen(false)
    }
    document.addEventListener('pointerdown', closeOnOutsideClick)
    return () => document.removeEventListener('pointerdown', closeOnOutsideClick)
  }, [])

  const commitNote = (id: string) => {
    onUpdateNote(id, draftNote)
    setEditingId(null)
  }

  return <div ref={rootRef} className="relative min-w-0 flex-1 basis-full text-xs text-zinc-600 sm:basis-80">
    <input
      value={query}
      disabled={disabled}
      onFocus={() => setOpen(true)}
      onChange={(event) => { setQuery(event.target.value); setOpen(true) }}
      onKeyDown={(event) => { if (event.key === 'Escape') setOpen(false) }}
      placeholder="历史连接：搜索主机、用户名、端口或备注"
      aria-label="搜索历史连接"
      role="combobox"
      aria-expanded={open}
      aria-controls="ssh-connection-history-list"
      className="h-8 w-full rounded border border-zinc-300 bg-white px-2 text-xs outline-none focus:border-teal-700 disabled:bg-zinc-100"
    />
    {open && <div className="absolute left-0 right-0 top-full z-20 mt-1 overflow-hidden rounded border border-zinc-300 bg-white shadow-lg">
      <div className="flex items-center justify-between border-b border-zinc-100 px-2 py-1.5 text-[10px] text-zinc-400">
        <span>仅保存成功连接，密码以明文存储</span>
        <button type="button" disabled={records.length === 0} onClick={() => { if (window.confirm('清空全部 SSH 连接历史？命令历史不会受影响。')) onClear() }} className="text-red-700 disabled:text-zinc-300">清空</button>
      </div>
      <div id="ssh-connection-history-list" role="listbox" className="max-h-64 overflow-auto">
        {visible.map((record) => <div key={record.id} role="option" aria-selected="false" className="border-b border-zinc-100 px-2 py-2 last:border-0 hover:bg-zinc-50">
          <div className="flex items-center gap-2">
            <button type="button" onClick={() => { onSelect(record); setOpen(false); setQuery('') }} className="min-w-0 flex-1 text-left">
              <span className="block truncate font-mono text-xs text-zinc-800">{record.username}@{record.host}:{record.port}</span>
              <span className="mt-0.5 block text-[10px] text-zinc-400">最近连接 {formatTime(record.lastConnectedAt)} · 已连接 {record.connectCount} 次{record.proxy ? ' · 代理' : ''}</span>
              {record.note && <span className="mt-0.5 block truncate text-[10px] text-teal-800" title={record.note}>用途：{record.note}</span>}
            </button>
            <button type="button" onClick={() => { setEditingId(record.id); setDraftNote(record.note) }} className="shrink-0 rounded border border-zinc-200 px-1.5 py-1 text-[10px] text-zinc-600">备注</button>
            <button type="button" onClick={() => { if (window.confirm(`删除 ${record.username}@${record.host}:${record.port} 的连接历史？`)) onDelete(record.id) }} className="shrink-0 rounded border border-zinc-200 px-1.5 py-1 text-[10px] text-red-700">删除</button>
          </div>
          {editingId === record.id && <div className="mt-2 flex gap-1">
            <input
              autoFocus
              value={draftNote}
              maxLength={100}
              placeholder="用途备注，例如：生产数据库"
              aria-label="编辑连接用途备注"
              onChange={(event) => setDraftNote(event.target.value)}
              onBlur={() => commitNote(record.id)}
              onKeyDown={(event) => {
                if (event.key === 'Enter') commitNote(record.id)
                else if (event.key === 'Escape') setEditingId(null)
              }}
              className="h-7 min-w-0 flex-1 rounded border border-zinc-300 px-2 text-xs outline-none focus:border-teal-700"
            />
            <button type="button" onMouseDown={(event) => event.preventDefault()} onClick={() => commitNote(record.id)} className="h-7 shrink-0 rounded bg-teal-800 px-2 text-[10px] text-white">保存</button>
          </div>}
        </div>)}
        {visible.length === 0 && <div className="px-2 py-3 text-zinc-400">{records.length === 0 ? '暂无历史连接' : '未找到匹配连接'}</div>}
      </div>
    </div>}
  </div>
}

function formatTime(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString()
}
