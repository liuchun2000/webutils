// 按连接目标记住 SSH 登录密码，与不含密码的连接历史分离，避免同一密码产生多份副本。
// 键由 sshTarget 规范化，包含主机、端口与用户名；明文保存在浏览器便利存储中。
import { sshTarget } from './sshHistory'

export const EMPTY_SAVED_PASSWORDS: Record<string, string> = {}

export function sshPasswordKey(host: string, port: number, username: string): string {
  return sshTarget(host, port, username).key
}

// 空密码表示忘记该目标的密码；纯函数返回新映射，供表单状态直接替换。
export function updateSavedPasswords(
  passwords: Record<string, string>,
  host: string,
  port: number,
  username: string,
  password: string,
): Record<string, string> {
  const key = sshPasswordKey(host, port, username)
  if (passwords[key] === password) return passwords
  const next = { ...passwords }
  if (password === '') delete next[key]
  else next[key] = password
  return next
}
