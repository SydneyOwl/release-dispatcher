import { locale, t } from './i18n'

const fallbackMessages: Record<string, string> = {
  login_required: '请先登录。',
  setup_required: '请先创建管理员。',
  invalid_login: '账号或密码错误。',
  invalid_code: '验证码无效或已使用。',
  invalid_ci_platform: 'CI 平台名称最多 40 个字符，不能包含控制字符，且仅适用于上传密钥。',
  not_found: '找不到该记录。',
  rate_limited: '请求过多，请稍后再试。',
  internal_error: '操作失败，请稍后重试。',
  unavailable: '服务暂不可用。',
}

const detailedMessages: [RegExp, string, string[]][] = [
  [/^项目中已有启用的客户端「(.+)」，请修改名称或起始编号。$/, '项目中已有启用的客户端「{name}」，请修改名称或起始编号。', ['name']],
  [/^构建号必须高于已发布过的最高构建号 (\d+)。$/, '构建号必须高于已发布过的最高构建号 {minimum}。', ['minimum']],
  [/^APK 包名为 (.+)，项目要求 (.+)。$/, 'APK 包名为 {actual}，项目要求 {expected}。', ['actual', 'expected']],
  [/^APK 必须包含 (.+) 原生库。$/, 'APK 必须包含 {abi} 原生库。', ['abi']],
  [/^APK versionName 为 (.+)，发布要求 (.+)。$/, 'APK versionName 为 {actual}，发布要求 {expected}。', ['actual', 'expected']],
  [/^APK versionCode 为 (.+)，发布要求 (\d+)。$/, 'APK versionCode 为 {actual}，发布要求 {expected}。', ['actual', 'expected']],
]

export function localizeAPIMessage(message: string): string {
  const translated = t(message)
  if (locale.value === 'zh-CN' || translated !== message) return translated
  for (const [pattern, source, names] of detailedMessages) {
    const match = message.match(pattern)
    if (match) return t(source, Object.fromEntries(names.map((name, index) => [name, match[index + 1]])))
  }
  return message
}

export class APIError extends Error {
  readonly status: number
  readonly code: string
  private readonly hasServerMessage: boolean

  constructor(status: number, payload?: { message?: string; error?: string }) {
    super(payload?.message || `请求失败（HTTP ${status}）。`)
    this.status = status
    this.code = payload?.error ?? ''
    this.hasServerMessage = Boolean(payload?.message)
  }

  localizedMessage(): string {
    if (this.hasServerMessage) return localizeAPIMessage(this.message)
    if (Object.hasOwn(fallbackMessages, this.code)) return t(fallbackMessages[this.code])
    return t('请求失败（HTTP {status}）。', { status: this.status })
  }
}

export async function request<T>(path: string, method = 'GET', body?: unknown, timeout = 25_000, signal?: AbortSignal): Promise<T> {
  const deadline = AbortSignal.timeout(timeout)
  const response = await fetch(`/api/admin${path}`, {
    method,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
    credentials: 'same-origin',
    redirect: 'error',
    signal: signal ? AbortSignal.any([deadline, signal]) : deadline,
  })
  if (response.status === 204) return undefined as T
  if (!response.ok) throw new APIError(response.status, await response.json().catch(() => undefined))
  return response.json() as Promise<T>
}

export function upload<T>(path: string, file: File, digest: string, progress: (percentage: number) => void, signal: AbortSignal, revision?: string, scriptBudget = 0): Promise<T> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    const abort = () => xhr.abort()
    signal.addEventListener('abort', abort, { once: true })
    xhr.addEventListener('loadend', () => signal.removeEventListener('abort', abort))
    xhr.open('PUT', `/api/admin${path}`)
    xhr.responseType = 'json'
    xhr.timeout = 300_000 + scriptBudget
    xhr.setRequestHeader('Content-Type', 'application/octet-stream')
    xhr.setRequestHeader('X-Artifact-Filename', encodeURIComponent(file.name))
    xhr.setRequestHeader('If-Match', `"${digest}"`)
    if (revision) xhr.setRequestHeader('X-Draft-Revision', revision)
    xhr.upload.addEventListener('progress', event => {
      if (event.lengthComputable) progress(Math.round(event.loaded / event.total * 100))
    })
    xhr.addEventListener('load', () => {
      if (xhr.status >= 200 && xhr.status < 300) resolve(xhr.response as T)
      else reject(new APIError(xhr.status, xhr.response))
    })
    xhr.addEventListener('error', () => reject(new Error('上传连接中断，请重试。')))
    xhr.addEventListener('timeout', () => reject(new Error('上传超时，请重试。')))
    xhr.addEventListener('abort', () => reject(new Error('上传已取消。')))
    xhr.send(file)
  })
}
