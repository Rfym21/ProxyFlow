import { useCallback, useEffect, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, ApiError, BatchState, StatusData } from '../lib/api'
import { timeAgo } from '../lib/format'
import { GlassCard, StatCard } from '../components/ui'

export default function OverviewPage({ token }: { token: string }) {
  const [status, setStatus] = useState<StatusData | null>(null)
  const [error, setError] = useState('')
  const [starting, setStarting] = useState(false)
  const [fraction, setFraction] = useState(0)
  const pollTimer = useRef<number | null>(null)

  const loadStatus = useCallback(async () => {
    try {
      const res = await api.status(token)
      setStatus(res.data || null)
      setError('')
      return res.data
    } catch (e) {
      setError(e instanceof ApiError ? e.message : '无法连接到 API 服务')
      if(e instanceof ApiError && e.status===503) setStatus(prev=>prev?.batch?{...prev,batch:{...prev.batch,running:false,status:'failed',error:e.message}}:prev)
      return undefined
    }
  }, [token])

  useEffect(() => {
    loadStatus()
    const timer = window.setInterval(loadStatus, 4000)
    return () => {
      window.clearInterval(timer)
      if (pollTimer.current) window.clearInterval(pollTimer.current)
    }
  }, [loadStatus])

  // 批量测活运行中时加快状态轮询
  const batch = status?.batch
  useEffect(() => {
    if (batch?.running && !pollTimer.current) {
      pollTimer.current = window.setInterval(loadStatus, 800)
    }
    if (!batch?.running && pollTimer.current) {
      window.clearInterval(pollTimer.current)
      pollTimer.current = null
    }
  }, [batch?.running, loadStatus])

  const startCheckAll = async () => {
    setStarting(true)
    try {
      const res = await api.startCheckAll(token)
      setStatus((prev) => (prev ? { ...prev, batch: res.data } : prev))
      loadStatus()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : '启动测活失败')
    } finally {
      setStarting(false)
    }
  }

  const percent = batch && batch.total > 0 ? Math.round((batch.done / batch.total) * 100) : 0

  return (
    <div className="space-y-6 animate-rise">
      {error && (
        <div className="glass rounded-[18px] px-4 py-3 text-[13px] text-[var(--color-negative)]">
          {error}
        </div>
      )}

      <div className="grid grid-cols-2 lg:grid-cols-4 gap-4">
        <StatCard
          label="池中代理"
          value={status ? status.pool_size : '—'}
          hint={status ? `${status.local_files.length} 个可写分组 · ${Math.max(0, status.sources.length - status.local_files.length)} 个远程列表` : '加载中'}
          accent
        />
        <StatCard
          label="已识别地区"
          value={status ? status.geo_cached : '—'}
          hint="已保存地理位置的代理数"
        />
        <StatCard
          label="来源数量"
          value={status ? status.sources.length : '—'}
          hint="数据库分组与远程订阅合计"
        />
        <StatCard
          label="上次同步"
          value={status ? timeAgo(status.checked_at) : '—'}
          hint="页面每 4 秒自动同步"
        />
      </div>

      {/* 一键测活 */}
      <GlassCard className="p-6 sm:p-7">
        <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-4">
          <div>
            <h2 className="text-[17px] font-semibold tracking-[-0.02em]">一键测活</h2>
            <p className="text-[13px] text-[var(--color-muted)] mt-1">
              并发检测池中全部代理的连通性与出口地区，结果会更新地区分布。
            </p>
          </div>
          <button
            onClick={startCheckAll}
            disabled={starting || batch?.running || !status?.pool_size}
            className="btn-primary shrink-0"
          >
            {batch?.running ? (
              <>
                <span className="w-1.5 h-1.5 rounded-full bg-white animate-pulse-dot" />
                测活中 {batch.done}/{batch.total}
              </>
            ) : (
              <>
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className="w-4 h-4">
                  <path d="M13 2L4.5 13.5H11L10 22l8.5-11.5H12L13 2z" />
                </svg>
                开始测活
              </>
            )}
          </button>
        </div>

        {batch && batch.total > 0 && (
          <div className="mt-6 space-y-3">
            <div className="h-2 rounded-full bg-white/55 overflow-hidden glass-inset">
              <div
                className="h-full rounded-full bg-gradient-to-r from-[#ffa45c] to-[#ff6a00] transition-all duration-500"
                style={{ width: `${percent}%` }}
              />
            </div>
            <div className="flex flex-wrap gap-x-6 gap-y-1 text-[13px]">
              <span className="text-[var(--color-muted)]">
                已测 <strong className="text-[var(--color-ink)] font-semibold">{batch.done}</strong> / {batch.total}
              </span>
              <span className="text-[#1f7a3a]">
                可用 <strong className="font-semibold">{batch.valid}</strong>
              </span>
              <span className="text-[#b4292e]">
                不可用 <strong className="font-semibold">{batch.invalid}</strong>
              </span>
              <span className="text-[var(--color-faint)]">
                {batch.skipped > 0 && <span>已变化，跳过 {batch.skipped} · </span>}{batch.scope === 'selected' ? '所选代理 · ' : '全池代理 · '}{batch.running ? '进行中' : batch.status === 'interrupted' ? '已中断' : batch.status === 'failed' ? '提交失败' : `完成于 ${timeAgo(batch.finishedAt || 0)}`}
              </span>
            </div>
          </div>
        )}
      </GlassCard>

      {/* 快捷入口 */}
      <div className="grid sm:grid-cols-3 gap-4">
        <QuickLink
          to="/proxies"
          title="代理管理"
          desc="查看列表、单个测试与筛选"
        />
        <QuickLink
          to="/regions"
          title="区域筛选"
          desc="按出口国家或地区挑选代理"
        />
        <QuickLink
          to="/transfer"
          title="导入导出"
          desc="批量粘贴导入或导出列表"
        />
      </div>
    </div>
  )
}

function QuickLink({ to, title, desc }: { to: string; title: string; desc: string }) {
  return (
    <Link
      to={to}
      className="glass rounded-[22px] p-5 group hover:-translate-y-0.5 transition-transform duration-200 block"
    >
      <div className="flex items-center justify-between">
        <span className="text-[14.5px] font-semibold">{title}</span>
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" className="w-4 h-4 text-[var(--color-faint)] group-hover:text-[var(--color-accent-deep)] group-hover:translate-x-0.5 transition-all">
          <path d="M9 6l6 6-6 6" />
        </svg>
      </div>
      <p className="text-[12.5px] text-[var(--color-muted)] mt-1.5">{desc}</p>
    </Link>
  )
}
