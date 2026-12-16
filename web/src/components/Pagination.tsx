import { FormEvent, useEffect, useState } from 'react'
import { GlassCard } from './ui'

interface PaginationProps {
  page: number
  pageSize: number
  total: number
  totalPages: number
  loading: boolean
  onPageChange: (page: number) => void
  onPageSizeChange: (size: number) => void
}

export default function Pagination({ page, pageSize, total, totalPages, loading, onPageChange, onPageSizeChange }: PaginationProps) {
  const [jump, setJump] = useState(String(page))
  useEffect(() => setJump(String(page)), [page])

  const goToPage = (e: FormEvent) => {
    e.preventDefault()
    const next = Number(jump)
    if (!loading && totalPages > 0 && Number.isInteger(next) && next >= 1 && next <= totalPages) {
      onPageChange(next)
    }
  }

  return (
    <GlassCard className="px-4 sm:px-5 py-4">
      <nav aria-label="代理列表分页" className="flex flex-wrap items-center justify-between gap-3 text-[12.5px]">
        <div className="flex flex-wrap items-center gap-3 text-[var(--color-muted)]">
          <span aria-live="polite">
            {total > 0 ? `${(page - 1) * pageSize + 1}–${Math.min(page * pageSize, total)}` : '0'} / 共 {total} 条
          </span>
          <select
            aria-label="每页条数"
            value={pageSize}
            onChange={(e) => onPageSizeChange(Number(e.target.value))}
            disabled={loading}
            className="input-glass !w-auto !py-1.5 !text-[12.5px]"
          >
            {[20, 50, 100].map((size) => <option key={size} value={size}>{size} 条 / 页</option>)}
          </select>
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <button className="btn-ghost !p-2 !text-[12px]" disabled={loading || page <= 1} onClick={() => onPageChange(1)}>首页</button>
          <button className="btn-ghost !p-2 !text-[12px]" disabled={loading || page <= 1} onClick={() => onPageChange(page - 1)}>上一页</button>
          <span className="px-1 tabular-nums text-[var(--color-muted)]">第 {totalPages ? page : 0} / {totalPages} 页</span>
          <button className="btn-ghost !p-2 !text-[12px]" disabled={loading || page >= totalPages} onClick={() => onPageChange(page + 1)}>下一页</button>
          <button className="btn-ghost !p-2 !text-[12px]" disabled={loading || page >= totalPages} onClick={() => onPageChange(totalPages)}>末页</button>
          <form onSubmit={goToPage} className="flex items-center gap-1.5 ml-1">
            <input
              aria-label="跳转页码" type="number" min={1} max={Math.max(1, totalPages)}
              value={jump} onChange={(e) => setJump(e.target.value)}
              disabled={loading || !totalPages}
              className="input-glass !w-[62px] !p-1.5 !text-[12.5px] text-center"
            />
            <button type="submit" className="btn-ghost !p-2 !text-[12px]" disabled={loading || !totalPages}>跳转</button>
          </form>
        </div>
      </nav>
    </GlassCard>
  )
}
