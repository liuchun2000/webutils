// 前端驱动注册表：把驱动名、展示标签、Console 组件、事件归约器与本地存储键前缀
// 收敛到一份声明中。新增带界面的协议时，在这里追加一项即可被 App 与 store 发现。
import { lazy, type ComponentType, type LazyExoticComponent } from 'react'
import {
  reduceFrameAndStreamEvent,
  reduceHttpEvent,
  reduceMqttEvent,
  reduceSshEvent,
  type DriverEventHandlers,
} from '../lib/eventReducer'

export interface DriverSpec {
  id: string
  label: string
  layout: 'http' | 'mqtt' | 'protocol'
  Console: LazyExoticComponent<ComponentType>
  storageKeyPrefix: string
  handlers: DriverEventHandlers
}

export const DRIVER_SPECS: Record<string, DriverSpec> = {
  http: {
    id: 'http', label: 'HTTP/HTTPS', layout: 'http',
    Console: lazy(() => import('../components/HttpConsole')),
    storageKeyPrefix: 'http', handlers: reduceHttpEvent,
  },
  mqtt: {
    id: 'mqtt', label: 'MQTT', layout: 'mqtt',
    Console: lazy(() => import('../components/MqttConsole')),
    storageKeyPrefix: 'mqtt', handlers: reduceMqttEvent,
  },
  tcp: {
    id: 'tcp', label: 'TCP', layout: 'protocol',
    Console: lazy(() => import('../components/ProtocolConsole')),
    storageKeyPrefix: 'tcp', handlers: reduceFrameAndStreamEvent,
  },
  udp: {
    id: 'udp', label: 'UDP', layout: 'protocol',
    Console: lazy(() => import('../components/ProtocolConsole')),
    storageKeyPrefix: 'udp', handlers: reduceFrameAndStreamEvent,
  },
  ws: {
    id: 'ws', label: 'WebSocket', layout: 'protocol',
    Console: lazy(() => import('../components/ProtocolConsole')),
    storageKeyPrefix: 'ws', handlers: reduceFrameAndStreamEvent,
  },
  ssh: {
    id: 'ssh', label: 'SSH', layout: 'protocol',
    Console: lazy(() => import('../components/ProtocolConsole')),
    storageKeyPrefix: 'ssh', handlers: reduceSshEvent,
  },
}

export const DRIVER_HANDLERS: Record<string, DriverEventHandlers> = Object.fromEntries(
  Object.values(DRIVER_SPECS).map((spec) => [spec.id, spec.handlers]),
)
