// API 请求封装：统一携带 X-API-Key，处理 JSON 响应与错误

export interface ApiResponse<T> {
  success: boolean
  message?: string
  data?: T
}

export interface ProxyTestResult {
  valid: boolean
  latencyMs: number
  ip?: string
  country?: string
  region?: string
  city?: string
  error?: string
  checkedAt: number
}

export interface GeoInfo {
  country: string
  region?: string
  city?: string
  ip?: string
  error?: string
}

export interface ProxyItem {
  state: 'active' | 'failed' | 'deleted'
  url: string
  host: string
  scheme: string
  type: string
  username?: string
  source: string
  sourceType: 'local' | 'remote'
  geo?: GeoInfo
  test?: ProxyTestResult
}

export interface StatusData {
  storage: string
  database: string
  writable_sources: string[]
  pool_size: number
  check_url: string
  sources: string[]
  local_files: string[]
  api_key_required: boolean
  geo_cached: number
  checked_at: number
  batch?: BatchState
}

export interface BatchState {
  status?: 'running' | 'completed' | 'interrupted' | 'failed'
  error?: string
  scope?: 'all' | 'selected'
  running: boolean
  total: number
  done: number
  valid: number
  invalid: number
  skipped: number
  startedAt: number
  finishedAt?: number
}

export interface ImportResult {
  Added: number
  Duplicates: number
  Invalid: number
  PoolSize: number
  Suppressed: number
}

export interface ProxyListParams {
  state?: string
  page?: number
  pageSize?: number
  q?: string
  type?: string
  status?: string
  source?: string
  country?: string
}

export interface ProxyPageData {
  total: number
  poolTotal: number
  count: number
  page: number
  pageSize: number
  totalPages: number
  country: string
  counts: Record<string, number>
  unknown: number
  sources: string[]
  proxies: ProxyItem[]
}

export class ApiError extends Error {
  status: number
  constructor(message: string, status: number) {
    super(message)
    this.status = status
  }
}

async function request<T>(
  path: string,
  token: string,
  init: RequestInit = {},
): Promise<ApiResponse<T>> {
  const headers: Record<string, string> = {
    ...(init.body ? { 'Content-Type': 'application/json' } : {}),
    ...((init.headers as Record<string, string>) || {}),
  }
  if (token) headers['X-API-Key'] = token

  const res = await fetch(`/api${path}`, { ...init, headers })
  const contentType = res.headers.get('content-type') || ''
  const payload = contentType.includes('application/json')
    ? await res.json()
    : null

  if (!res.ok) {
    if(res.status===401 && token && localStorage.getItem('pf_api_key')===token) window.dispatchEvent(new Event('pf-auth-expired'))
    throw new ApiError(payload?.message || `请求失败（HTTP ${res.status}）`, res.status)
  }
  if (payload && payload.success === false) {
    throw new ApiError(payload.message || '操作失败', res.status)
  }
  return payload as ApiResponse<T>
}

export const api = {
  status: (token: string) => request<StatusData>('/status', token),
  proxies: (token: string, params: ProxyListParams = {}, signal?: AbortSignal) =>
    request<ProxyPageData>(`/proxies?${listQuery(params)}`, token, { signal }),
  importProxies: (token: string, content: string, target: string, replace: boolean) =>
    request<ImportResult>('/import', token, {
      method: 'POST',
      body: JSON.stringify({ content, target, replace }),
    }),
  exportURL: (token: string, source = '', state = 'active') => {
    const params = new URLSearchParams()
    if (source) params.set('source', source)
    params.set('state', state)
    if (token) params.set('key', token)
    return `/api/export${params.toString() ? `?${params.toString()}` : ''}`
  },
  testProxy: (token: string, proxy: string) =>
    request<ProxyTestResult>('/test-proxy', token, {
      method: 'POST',
      body: JSON.stringify({ proxy }),
    }),
  startCheckAll: (token: string) =>
    request<BatchState>('/check-all/start', token, { method: 'POST' }),
  startCheckSelected: (token: string, proxies: string[]) =>
    request<BatchState>('/check-selected/start', token, {
      method: 'POST',
      body: JSON.stringify({ proxies }),
    }),
  checkAllStatus: (token: string) => request<BatchState>('/check-all/status', token),
  regions: (token: string, params: ProxyListParams = {}, signal?: AbortSignal) =>
    request<ProxyPageData>(`/geo?${listQuery(params)}`, token, { signal }),
  changeState: (token: string, proxies: string[], action: 'delete' | 'restore') =>
    request<void>("/proxies/" + action, token, { method: 'POST', body: JSON.stringify({ proxies }) }),
  clearGeo: (token: string) =>
    request<void>('/geo/refresh', token, { method: 'POST' }),
}

function listQuery(params: ProxyListParams) {
  const query = new URLSearchParams()
  Object.entries(params).forEach(([key, value]) => {
    if (value !== undefined && value !== '') query.set(key, String(value))
  })
  return query.toString()
}

export interface AppSettings {
  proxyPort: string
  apiEnabled: boolean
  apiPort: string
  authUsername: string
  maxIdleConns: number
  maxIdleConnsPerHost: number
  maxRetryCount: number
  requestTimeoutSeconds: number
  accessLog: boolean
  proxyURLs: string[]
  proxyURLIntervalSeconds: number
  checkURL: string
  checkRetry: number
}
export interface SettingsData {
  settings: AppSettings
  revision: number
  apiKeySet: boolean
  authPasswordSet: boolean
  restartRequired: boolean
  liveFields: string[]
}
export const settingsApi = {
  get: (token: string) => request<SettingsData>('/settings', token),
  save: (token: string, revision: number, settings: AppSettings, newAPIKey?: string, newAuthPassword?: string) =>
    request<SettingsData>('/settings', token, { method: 'PUT', body: JSON.stringify({ revision, settings, newAPIKey, newAuthPassword }) }),
}
