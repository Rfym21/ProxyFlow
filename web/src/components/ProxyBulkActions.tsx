import { useEffect, useRef, useState } from 'react'
import { BatchState, ProxyItem } from '../lib/api'
import { ProxySelection } from '../lib/useProxySelection'
import { GlassCard } from './ui'

interface BulkActionsProps {
  items: ProxyItem[]
  selection: ProxySelection
  loading: boolean
  busy: boolean
  batch: BatchState | null
  onTest: () => Promise<void>
  allowTest?: boolean
  onChangeState?: () => Promise<void>
  stateAction?: string
}

export function ProxyCheckbox({ checked, onChange, label, mixed = false, disabled = false }: {
  checked: boolean
  onChange: () => void
  label: string
  mixed?: boolean
  disabled?: boolean
}) {
  const ref = useRef<HTMLInputElement>(null)
  useEffect(() => { if (ref.current) ref.current.indeterminate = mixed }, [mixed])
  return (
    <input ref={ref} type="checkbox" checked={checked} onChange={onChange} disabled={disabled}
      aria-label={label} className="proxy-checkbox shrink-0" />
  )
}

export default function ProxyBulkActions({ items, selection, loading, busy, batch, onTest, allowTest = true, onChangeState, stateAction }: BulkActionsProps) {
  const { selected, togglePage, invertPage, clear } = selection
  const urls = items.map((item) => item.url)
  const onPage = urls.filter((url) => selected.has(url)).length
  const total = selected.size
  const [notice, setNotice] = useState('')
  const [copying, setCopying] = useState(false)
  useEffect(() => setNotice(''), [selected])

  const exportSelected = () => {
    const blob = new Blob([[...selected].join('\n') + '\n'], { type: 'text/plain;charset=utf-8' })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = 'proxyflow-selected.txt'
    document.body.appendChild(link)
    link.click()
    link.remove()
    window.setTimeout(() => URL.revokeObjectURL(url), 1000)
    setNotice(`已导出 ${total} 个所选代理`)
  }

  const copySelected = async () => {
    setCopying(true)
    try {
      await navigator.clipboard.writeText([...selected].join('\n'))
      setNotice(`已复制 ${total} 个所选代理`)
    } catch {
      setNotice('复制失败，请使用导出所选')
    } finally {
      setCopying(false)
    }
  }

  return (
    <GlassCard className="px-4 sm:px-5 py-3.5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-[12.5px]">
          <label className="inline-flex items-center gap-2 cursor-pointer text-[var(--color-muted)]">
            <ProxyCheckbox label="全选当前页" checked={urls.length > 0 && onPage === urls.length}
              mixed={onPage > 0 && onPage < urls.length} disabled={loading || !urls.length}
              onChange={() => togglePage(urls)} />
            全选当前页
          </label>
          <button className="text-[var(--color-muted)] disabled:opacity-40 cursor-pointer hover:text-[var(--color-ink)]"
            disabled={loading || !urls.length} onClick={() => invertPage(urls)}>反选本页</button>
          <span aria-live="polite" className="text-[var(--color-muted)]">
            已选 <strong className="font-semibold text-[var(--color-accent-deep)]">{total}</strong> 项
            {total > 0 && <span className="text-[var(--color-faint)]"> · 本页 {onPage} 项{total > onPage ? `，其他页 ${total - onPage} 项` : ''}</span>}
          </span>
          {total > 0 && <button onClick={clear} className="text-[var(--color-muted)] hover:text-[var(--color-ink)] cursor-pointer">清空选择</button>}
        </div>
        <div className="flex flex-wrap gap-2">
          <button disabled={!total || busy || loading || !allowTest} onClick={() => void onTest()} className="btn-primary !px-3.5 !py-1.5 !text-[12px]">测活所选</button>
          {onChangeState && <button disabled={!total || busy || loading} onClick={() => void onChangeState()} className="btn-ghost !px-3.5 !py-1.5 !text-[12px]">{stateAction}</button>}
          <button disabled={!total || copying} onClick={() => void copySelected()} className="btn-ghost !px-3.5 !py-1.5 !text-[12px]">{copying ? '复制中…' : '复制所选'}</button>
          <button disabled={!total} onClick={exportSelected} className="btn-ghost !px-3.5 !py-1.5 !text-[12px]">导出所选</button>
        </div>
      </div>
      {batch && batch.total > 0 && (
        <div role="status" className="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-[12px] text-[var(--color-muted)]">
          <span>{batch.scope === 'selected' ? '所选代理测活' : '全池测活'}{batch.running ? '中' : batch.status === 'interrupted' ? '已中断' : batch.status === 'failed' ? '失败' : '完成'} · {batch.done} / {batch.total}</span>
          <span className="text-[#1f7a3a]">可用 {batch.valid}</span>
          <span className="text-[#b4292e]">不可用 {batch.invalid}</span>
          {batch.skipped > 0 && <span>已变化，跳过 {batch.skipped}</span>}
          {batch.error && <span>{batch.error}</span>}
        </div>
      )}
      {notice && <p role="status" className="mt-2 text-[12px] text-[var(--color-muted)]">{notice}</p>}
    </GlassCard>
  )
}
