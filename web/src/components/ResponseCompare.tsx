import { useMemo } from 'react'
import type { HttpResponseData } from '../lib/eventReducer'
import { formatByteSize, responseSizeBytes } from '../lib/httpResponse'
import {
  MAX_DIFF_LINES,
  compareResponseBodies,
  diffHeaders,
  type DiffLineType,
} from '../lib/responseDiff'

function statusLabel(resp: HttpResponseData): string {
  if (!resp.statusText) return String(resp.status)
  // 后端响应事件的 statusText 可能是完整状态行（"200 OK"），也可能是原因短语（"OK"）。
  return resp.statusText.startsWith(String(resp.status))
    ? resp.statusText
    : `${resp.status} ${resp.statusText}`
}

function flagsLabel(resp: HttpResponseData): string {
  const parts: string[] = []
  if (resp.truncated) parts.push('truncated')
  if (resp.readError) parts.push(`read error: ${resp.readError}`)
  return parts.length ? parts.join('; ') : '—'
}

function lineClass(type: DiffLineType): string {
  if (type === 'add') return 'bg-green-50 text-green-800'
  if (type === 'remove') return 'bg-red-50 text-red-800'
  return 'text-zinc-700'
}

// ResponseCompare 以「基准 / 当前」两列展示元数据、Header 差异与 Body 行级差异。
export default function ResponseCompare({
  base,
  current,
}: {
  base: HttpResponseData
  current: HttpResponseData
}) {
  const headersDiff = useMemo(() => diffHeaders(base.headers, current.headers), [base, current])
  const body = useMemo(() => compareResponseBodies(base, current), [base, current])

  const baseSize = responseSizeBytes(base)
  const currentSize = responseSizeBytes(current)
  const summaryRows = [
    {
      label: '状态',
      base: statusLabel(base),
      current: statusLabel(current),
      changed: statusLabel(base) !== statusLabel(current),
    },
    {
      label: '耗时',
      base: `${base.durationMs} ms`,
      current: `${current.durationMs} ms`,
      changed: base.durationMs !== current.durationMs,
    },
    {
      label: '大小',
      base: formatByteSize(baseSize),
      current: formatByteSize(currentSize),
      changed: baseSize !== currentSize,
    },
    {
      label: '最终 URL',
      base: base.finalUrl ?? '—',
      current: current.finalUrl ?? '—',
      changed: (base.finalUrl ?? '') !== (current.finalUrl ?? ''),
    },
  ]
  if (base.truncated || current.truncated || base.readError || current.readError) {
    const baseFlags = flagsLabel(base)
    const currentFlags = flagsLabel(current)
    summaryRows.push({
      label: '标记',
      base: baseFlags,
      current: currentFlags,
      changed: baseFlags !== currentFlags,
    })
  }

  return (
    <div className="space-y-3 text-xs">
      <div>
        <div className="grid grid-cols-[56px_1fr_1fr] gap-2 border-b border-zinc-200 pb-1 text-zinc-400">
          <span />
          <span>基准</span>
          <span>当前</span>
        </div>
        {summaryRows.map((row) => (
          <div key={row.label} className="grid grid-cols-[56px_1fr_1fr] gap-2 py-0.5">
            <span className="text-zinc-500">{row.label}</span>
            <span className={`break-all ${row.changed ? 'text-amber-700' : 'text-zinc-700'}`}>
              {row.base}
            </span>
            <span className={`break-all ${row.changed ? 'text-amber-700' : 'text-zinc-700'}`}>
              {row.current}
            </span>
          </div>
        ))}
      </div>

      <div>
        <div className="mb-1 text-zinc-500">Headers 差异</div>
        {headersDiff.length === 0 ? (
          <div className="text-zinc-600">Headers 一致</div>
        ) : (
          <div className="space-y-1 font-mono text-[11px] leading-4">
            {headersDiff.map((diff) => (
              <div key={diff.name}>
                <div className="text-zinc-600">{diff.name}</div>
                {diff.base.length > 0 ? (
                  diff.base.map((value, i) => (
                    <div key={`base-${i}`} className="whitespace-pre-wrap break-all bg-red-50 text-red-800">
                      - {value}
                    </div>
                  ))
                ) : (
                  <div className="bg-red-50 text-red-800">- （无）</div>
                )}
                {diff.current.length > 0 ? (
                  diff.current.map((value, i) => (
                    <div key={`current-${i}`} className="whitespace-pre-wrap break-all bg-green-50 text-green-800">
                      + {value}
                    </div>
                  ))
                ) : (
                  <div className="bg-green-50 text-green-800">+ （无）</div>
                )}
              </div>
            ))}
          </div>
        )}
      </div>

      <div>
        <div className="mb-1 text-zinc-500">Body 差异</div>
        {body.kind === 'binary' ? (
          <div className="text-zinc-600">
            {body.equal
              ? '二进制响应体字节一致'
              : '二进制响应体字节不同（不展开逐行差异，可分别导出后对比）'}
          </div>
        ) : body.diff.kind === 'equal' ? (
          <div className="text-zinc-600">响应体一致</div>
        ) : body.diff.kind === 'tooLarge' ? (
          <div className="text-amber-700">响应体过大，未展开逐行差异，请导出后对比</div>
        ) : (
          <>
            {body.diff.truncated && (
              <div className="mb-1 text-amber-700">
                差异超过 {MAX_DIFF_LINES} 行，仅显示前 {MAX_DIFF_LINES} 行
              </div>
            )}
            <div className="whitespace-pre-wrap break-all font-mono text-[11px] leading-4">
              {body.diff.lines.map((line, i) => (
                <div key={i} className={lineClass(line.type)}>
                  {line.type === 'add' ? '+ ' : line.type === 'remove' ? '- ' : '  '}
                  {line.text || ' '}
                </div>
              ))}
            </div>
          </>
        )}
      </div>
    </div>
  )
}
