import { useCallback, useEffect, useRef, useState } from 'react'
import { api, ApiError, ProxyListParams, ProxyPageData } from './api'

// 切页、筛选和手动刷新共享请求；取消过时请求，避免慢响应覆盖新筛选结果。
export function useProxyPage(token: string, params: ProxyListParams, endpoint: 'proxies' | 'regions') {
  const [data, setData] = useState<ProxyPageData | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const activeRequest = useRef<AbortController | null>(null)

  const load = useCallback(async () => {
    activeRequest.current?.abort()
    const controller = new AbortController()
    activeRequest.current = controller
    setLoading(true)
    try {
      const res = await api[endpoint](token, params, controller.signal)
      if (controller.signal.aborted) return
      setData(res.data || null)
      setError('')
    } catch (e) {
      if (controller.signal.aborted) return
      setData(null)
      setError(e instanceof ApiError ? e.message : '加载代理列表失败')
    } finally {
      if (!controller.signal.aborted) setLoading(false)
    }
  }, [token, params, endpoint])

  useEffect(() => {
    void load()
    return () => activeRequest.current?.abort()
  }, [load])

  return { data, loading, error, setError, load }
}
