import { useEffect, useState } from 'react'

export function useSavedValue<T>(key: string, defaultValue: T): [T, (value: T) => void] {
  const read = () => {
    try {
      const saved = localStorage.getItem(`webutils.settings.${key}`)
      if (!saved) return defaultValue
      const parsed: unknown = JSON.parse(saved)
      return typeof parsed === typeof defaultValue ? parsed as T : defaultValue
    } catch {
      return defaultValue
    }
  }
  const [state, setState] = useState({ key, value: read() })

  useEffect(() => {
    setState({ key, value: read() })
  }, [key])

  useEffect(() => {
    if (state.key !== key) return
    try {
      localStorage.setItem(`webutils.settings.${key}`, JSON.stringify(state.value))
    } catch {
      // 浏览器存储不可用时继续使用当前页面内的参数。
    }
  }, [key, state])

  return [state.key === key ? state.value : defaultValue, (value) => setState({ key, value })]
}
