import { reloadSavedValues } from './savedSettings'

// 集中列出 localStorage 中保存密码的键；非敏感设置与 SSH 主机指纹信任库不在此列。
export const SAVED_CREDENTIAL_KEYS = [
  'webutils.settings.ssh.password',
  'webutils.settings.ssh.savedPasswords',
  'webutils.settings.mqtt.password',
  'webutils.settings.ssh.proxyPassword',
  'webutils.settings.http.proxy.password',
  'webutils.settings.ws.proxy.password',
  'webutils.settings.tcp.proxy.password',
  'webutils.settings.udp.proxy.password',
  'webutils.settings.mqtt.proxy.password',
] as const

// 清除表单中已保存的密码，并通知已挂载的表单重新读取存储。
export function clearSavedCredentials(): number {
  let removed = 0
  for (const key of SAVED_CREDENTIAL_KEYS) {
    if (localStorage.getItem(key) !== null) {
      localStorage.removeItem(key)
      removed++
    }
  }
  reloadSavedValues()
  return removed
}
