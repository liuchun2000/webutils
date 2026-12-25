import { useEffect, useState } from 'react'

const STORAGE_PREFIX = 'webutils.settings.'
const reloadListeners = new Set<() => void>()

// 通知所有已挂载的表单从 localStorage 重新读取，保证清除凭据后界面同步。
export function reloadSavedValues() {
  for (const listener of reloadListeners) listener()
}

export function readSavedValue<T>(storageKey: string, defaultValue: T): T {
  try {
    const saved = localStorage.getItem(storageKey)
    if (!saved) return defaultValue
    const parsed: unknown = JSON.parse(saved)
    return typeof parsed === typeof defaultValue ? parsed as T : defaultValue
  } catch {
    return defaultValue
  }
}

export function writeSavedValue<T>(storageKey: string, value: T, defaultValue: T) {
  try {
    // 清除凭据后键已被移除，避免默认值被重新写回。
    if (value === defaultValue && localStorage.getItem(storageKey) === null) return
    localStorage.setItem(storageKey, JSON.stringify(value))
  } catch {
    // 浏览器存储不可用时继续使用当前页面内的参数。
  }
}

export function useSavedValue<T>(key: string, defaultValue: T): [T, (value: T) => void] {
  const storageKey = `${STORAGE_PREFIX}${key}`
  const read = () => readSavedValue(storageKey, defaultValue)
  const [state, setState] = useState({ key, value: read() })

  useEffect(() => {
    setState({ key, value: read() })
  }, [key])

  useEffect(() => {
    if (state.key !== key) return
    writeSavedValue(storageKey, state.value, defaultValue)
  }, [key, state, defaultValue, storageKey])

  useEffect(() => {
    const reload = () => setState({ key, value: read() })
    reloadListeners.add(reload)
    return () => { reloadListeners.delete(reload) }
  }, [key])

  return [state.key === key ? state.value : defaultValue, (value) => setState({ key, value })]
}
