// @vitest-environment happy-dom
// useSavedValue 的组件级测试：覆盖本地存储回填、切换存储键（切换协议面板）与清除凭据后的重新读取。
import { act, useState } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { reloadSavedValues, useSavedValue } from './savedSettings'

// 告知 React 当前处于 act 测试环境，避免控制台告警
const reactGlobal = globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
reactGlobal.IS_REACT_ACT_ENVIRONMENT = true

interface ProbeProps {
  storageKey: string
  defaultValue: string
  onValue: (value: string, setValue: (value: string) => void) => void
}

function Probe({ storageKey, defaultValue, onValue }: ProbeProps) {
  const [value, setValue] = useSavedValue(storageKey, defaultValue)
  onValue(value, setValue)
  return <div>{value}</div>
}

// 模拟父组件持有的表单：通过按钮在测试里触发重渲染（如切换驱动后传入新的 storageKey）
function Host({ storageKey, onValue }: { storageKey: string; onValue: ProbeProps['onValue'] }) {
  const [key, setKey] = useState(storageKey)
  return (
    <div>
      <button type="button" onClick={() => setKey('probe.other')}>switch</button>
      <Probe storageKey={key} defaultValue="127.0.0.1" onValue={onValue} />
    </div>
  )
}

let container: HTMLDivElement
let root: Root

beforeEach(() => {
  localStorage.clear()
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
})

afterEach(() => {
  act(() => root.unmount())
  container.remove()
})

describe('useSavedValue（组件）', () => {
  it('首次渲染回填本地存储值，修改后写回存储', () => {
    localStorage.setItem('webutils.settings.probe.host', JSON.stringify('10.0.0.1'))
    let latest: { value: string; set: (value: string) => void } = { value: '', set: () => {} }
    act(() => {
      root.render(<Probe storageKey="probe.host" defaultValue="127.0.0.1" onValue={(value, set) => { latest = { value, set } }} />)
    })
    expect(latest.value).toBe('10.0.0.1')

    act(() => latest.set('10.0.0.2'))
    expect(latest.value).toBe('10.0.0.2')
    expect(localStorage.getItem('webutils.settings.probe.host')).toBe(JSON.stringify('10.0.0.2'))
  })

  it('切换存储键时直接显示新键对应值，不残留旧值', () => {
    localStorage.setItem('webutils.settings.probe.host', JSON.stringify('ssh-host'))
    localStorage.setItem('webutils.settings.probe.other', JSON.stringify('other-host'))
    let latest: { value: string; set: (value: string) => void } = { value: '', set: () => {} }
    act(() => {
      root.render(<Host storageKey="probe.host" onValue={(value, set) => { latest = { value, set } }} />)
    })
    expect(latest.value).toBe('ssh-host')

    const button = container.querySelector('button')
    expect(button).not.toBeNull()
    act(() => button?.click())
    expect(latest.value).toBe('other-host')

    act(() => latest.set('edited'))
    expect(localStorage.getItem('webutils.settings.probe.other')).toBe(JSON.stringify('edited'))
    expect(localStorage.getItem('webutils.settings.probe.host')).toBe(JSON.stringify('ssh-host'))
  })

  it('清除已保存凭据后 reloadSavedValues 重新回填为默认值', () => {
    localStorage.setItem('webutils.settings.probe.host', JSON.stringify('saved'))
    let latest: { value: string; set: (value: string) => void } = { value: '', set: () => {} }
    act(() => {
      root.render(<Probe storageKey="probe.host" defaultValue="127.0.0.1" onValue={(value, set) => { latest = { value, set } }} />)
    })
    expect(latest.value).toBe('saved')

    localStorage.removeItem('webutils.settings.probe.host')
    act(() => reloadSavedValues())
    expect(latest.value).toBe('127.0.0.1')

    // 外部写入新值后同样能通过 reloadSavedValues 同步回填
    localStorage.setItem('webutils.settings.probe.host', JSON.stringify('restored'))
    act(() => reloadSavedValues())
    expect(latest.value).toBe('restored')
  })
})
