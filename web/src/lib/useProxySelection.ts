import { useCallback, useEffect, useState } from 'react'

// 选择只保存已加载代理的 URL，跨页保留；筛选变化时清空，避免操作隐藏的旧结果。
export function useProxySelection(filterKey: string) {
  const [selected, setSelected] = useState<Set<string>>(() => new Set())

  useEffect(() => setSelected(new Set()), [filterKey])

  const toggle = useCallback((url: string) => {
    setSelected((prev) => {
      const next = new Set(prev)
      if (next.has(url)) next.delete(url)
      else next.add(url)
      return next
    })
  }, [])

  const togglePage = useCallback((urls: string[]) => {
    setSelected((prev) => {
      const next = new Set(prev)
      const allSelected = urls.every((url) => prev.has(url))
      urls.forEach((url) => allSelected ? next.delete(url) : next.add(url))
      return next
    })
  }, [])

  const invertPage = useCallback((urls: string[]) => {
    setSelected((prev) => {
      const next = new Set(prev)
      urls.forEach((url) => next.has(url) ? next.delete(url) : next.add(url))
      return next
    })
  }, [])

  const clear = useCallback(() => setSelected(new Set()), [])

  return { selected, toggle, togglePage, invertPage, clear }
}

export type ProxySelection = ReturnType<typeof useProxySelection>
