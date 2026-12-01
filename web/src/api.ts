export class APIError extends Error {
  readonly status: number
  readonly code: string

  constructor(status: number, payload?: { message?: string; error?: string }) {
    super(payload?.message || `请求失败（HTTP ${status}）。`)
    this.status = status
    this.code = payload?.error ?? ''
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
