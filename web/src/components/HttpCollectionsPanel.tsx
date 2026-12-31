// HTTP 请求集合与环境变量管理条：选择/保存/删除已保存请求，
// 切换当前环境并编辑环境变量。实际持久化由父组件通过 onCollectionsChange 完成。
import { useState } from 'react'
import {
  addEnvironment,
  deleteEnvironment,
  setActiveEnvironment,
  updateEnvironment,
  type HttpCollectionState,
  type HttpEnvironment,
  type HttpEnvironmentVariable,
} from '../lib/httpCollections'

interface HttpCollectionsPanelProps {
  collections: HttpCollectionState
  selectedRequestId: string | null
  requestName: string
  onRequestNameChange: (name: string) => void
  onCollectionsChange: (next: HttpCollectionState) => void
  onSelectRequest: (id: string | null) => void
  onSaveRequest: () => void
  onDeleteRequest: () => void
  onNewRequest: () => void
}

export default function HttpCollectionsPanel({
  collections,
  selectedRequestId,
  requestName,
  onRequestNameChange,
  onCollectionsChange,
  onSelectRequest,
  onSaveRequest,
  onDeleteRequest,
  onNewRequest,
}: HttpCollectionsPanelProps) {
  const [managing, setManaging] = useState(false)
  const activeEnv = collections.environments.find((env) => env.id === collections.activeEnvironmentId) ?? null

  const addEnv = () => {
    const added = addEnvironment(collections, `环境 ${collections.environments.length + 1}`)
    // 新建后直接切换到新环境，方便马上编辑变量。
    onCollectionsChange(setActiveEnvironment(added.state, added.environment.id))
    setManaging(true)
  }

  const updateActive = (patch: Partial<Pick<HttpEnvironment, 'name' | 'variables'>>) => {
    if (!activeEnv) return
    onCollectionsChange(updateEnvironment(collections, activeEnv.id, patch))
  }

  const updateVariable = (index: number, patch: Partial<HttpEnvironmentVariable>) => {
    if (!activeEnv) return
    updateActive({
      variables: activeEnv.variables.map((variable, i) => (i === index ? { ...variable, ...patch } : variable)),
    })
  }

  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center gap-2 text-xs text-zinc-600">
        <label className="flex items-center gap-1.5">
          <span className="text-zinc-500">请求</span>
          <select
            value={selectedRequestId ?? ''}
            onChange={(e) => onSelectRequest(e.target.value || null)}
            className="h-8 max-w-44 rounded border border-zinc-300 bg-white px-1.5 text-xs"
          >
            <option value="">— 未选择 —</option>
            {collections.requests.map((request) => (
              <option key={request.id} value={request.id}>{request.name}</option>
            ))}
          </select>
        </label>
        <input
          value={requestName}
          onChange={(e) => onRequestNameChange(e.target.value)}
          placeholder="请求名称"
          className="h-8 w-32 rounded border border-zinc-300 bg-white px-2 text-xs outline-none focus:border-teal-600"
        />
        <button
          type="button"
          onClick={onSaveRequest}
          className="h-8 rounded border border-zinc-300 bg-white px-2 text-xs text-zinc-700 hover:bg-zinc-50"
        >
          保存
        </button>
        {selectedRequestId && (
          <button
            type="button"
            onClick={onDeleteRequest}
            className="h-8 rounded border border-zinc-300 bg-white px-2 text-xs text-zinc-700 hover:bg-zinc-50"
          >
            删除
          </button>
        )}
        <button
          type="button"
          onClick={onNewRequest}
          className="h-8 rounded border border-zinc-300 bg-white px-2 text-xs text-zinc-700 hover:bg-zinc-50"
        >
          新建
        </button>
        <span className="mx-1 text-zinc-300">|</span>
        <label className="flex items-center gap-1.5">
          <span className="text-zinc-500">环境</span>
          <select
            value={collections.activeEnvironmentId ?? ''}
            onChange={(e) => onCollectionsChange(setActiveEnvironment(collections, e.target.value || null))}
            className="h-8 max-w-44 rounded border border-zinc-300 bg-white px-1.5 text-xs"
          >
            <option value="">无环境</option>
            {collections.environments.map((env) => (
              <option key={env.id} value={env.id}>{env.name || '(未命名)'}</option>
            ))}
          </select>
        </label>
        <button
          type="button"
          onClick={() => setManaging((value) => !value)}
          className={`h-8 rounded border px-2 text-xs ${
            managing
              ? 'border-teal-600 bg-teal-50 text-teal-700'
              : 'border-zinc-300 bg-white text-zinc-700 hover:bg-zinc-50'
          }`}
        >
          {managing ? '收起环境' : '管理环境'}
        </button>
      </div>

      {managing && (
        <div className="rounded-md border border-zinc-200 bg-zinc-50 p-2 text-xs">
          <div className="mb-2 text-zinc-500">
            在 URL、Headers、Body 中用 {'{{变量名}}'} 引用当前环境变量；选中环境后未定义的变量会阻止发送，未选环境时按字面量发送。
          </div>
          {activeEnv ? (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-zinc-500">环境名称</span>
                <input
                  value={activeEnv.name}
                  onChange={(e) => updateActive({ name: e.target.value })}
                  className="h-8 w-44 rounded border border-zinc-300 bg-white px-2 text-xs outline-none focus:border-teal-600"
                />
                <button
                  type="button"
                  onClick={addEnv}
                  className="h-8 rounded border border-zinc-300 bg-white px-2 text-xs text-zinc-700 hover:bg-zinc-50"
                >
                  新建环境
                </button>
                <button
                  type="button"
                  onClick={() => onCollectionsChange(deleteEnvironment(collections, activeEnv.id))}
                  className="h-8 rounded border border-zinc-300 bg-white px-2 text-xs text-zinc-700 hover:bg-zinc-50"
                >
                  删除环境
                </button>
              </div>
              <div className="mt-2 space-y-1.5">
                {activeEnv.variables.map((variable, index) => (
                  <div key={index} className="flex items-center gap-1.5">
                    <input
                      value={variable.key}
                      onChange={(e) => updateVariable(index, { key: e.target.value })}
                      placeholder="变量名"
                      className="h-8 w-36 rounded border border-zinc-300 bg-white px-2 font-mono text-xs outline-none focus:border-teal-600"
                    />
                    <span className="text-zinc-400">=</span>
                    <input
                      value={variable.value}
                      onChange={(e) => updateVariable(index, { value: e.target.value })}
                      placeholder="变量值"
                      className="h-8 min-w-0 flex-1 rounded border border-zinc-300 bg-white px-2 font-mono text-xs outline-none focus:border-teal-600"
                    />
                    <button
                      type="button"
                      onClick={() => updateActive({
                        variables: activeEnv.variables.filter((_, i) => i !== index),
                      })}
                      title="删除变量"
                      className="px-1 text-zinc-400 hover:text-red-700"
                    >
                      ×
                    </button>
                  </div>
                ))}
                <button
                  type="button"
                  onClick={() => updateActive({
                    variables: [...activeEnv.variables, { key: '', value: '' }],
                  })}
                  className="rounded border border-zinc-300 bg-white px-2 py-1 text-xs text-zinc-700 hover:bg-zinc-50"
                >
                  添加变量
                </button>
              </div>
            </>
          ) : (
            <div className="flex items-center gap-2 text-zinc-500">
              <span>还没有环境，新建一个环境并添加变量。</span>
              <button
                type="button"
                onClick={addEnv}
                className="rounded border border-zinc-300 bg-white px-2 py-1 text-xs text-zinc-700 hover:bg-zinc-50"
              >
                新建环境
              </button>
            </div>
          )}
        </div>
      )}
    </div>
  )
}
