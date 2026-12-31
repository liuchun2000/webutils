// SSH 认证配置构造：把表单值转换为 session.create 的认证字段。
// 私钥与口令仅在 privateKey 模式下提交，不进入连接历史或浏览器存储。
export type SshAuthMethod = 'password' | 'privateKey' | 'agent'

export interface SshAuthFields {
  authMethod: SshAuthMethod
  password: string
  privateKey: string
  privateKeyPassphrase: string
}

export function normalizeSshAuthMethod(value: unknown): SshAuthMethod {
  return value === 'privateKey' || value === 'agent' ? value : 'password'
}

export function buildSshAuthConfig(fields: SshAuthFields): Record<string, string> {
  switch (fields.authMethod) {
    case 'privateKey':
      if (fields.privateKey.trim() === '') throw new Error('SSH private key is required')
      return {
        authMethod: 'privateKey',
        privateKey: fields.privateKey,
        privateKeyPassphrase: fields.privateKeyPassphrase,
      }
    case 'agent':
      return { authMethod: 'agent' }
    default:
      if (fields.password === '') throw new Error('SSH password is required')
      return { authMethod: 'password', password: fields.password }
  }
}
