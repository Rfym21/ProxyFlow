// 通用玻璃卡片与状态徽章

import { ReactNode } from 'react'

export function GlassCard({
  children,
  className = '',
  strong = false,
}: {
  children: ReactNode
  className?: string
  strong?: boolean
}) {
  return (
    <div className={`${strong ? 'glass-strong' : 'glass'} rounded-[24px] ${className}`}>
      {children}
    </div>
  )
}

export function StatCard({
  label,
  value,
  hint,
  accent = false,
}: {
  label: string
  value: ReactNode
  hint?: string
  accent?: boolean
}) {
  return (
    <GlassCard className="p-5 sm:p-6 flex flex-col gap-1.5">
      <span className="text-[12px] font-medium text-[var(--color-muted)] tracking-[0.02em]">
        {label}
      </span>
      <span
        className={`text-[30px] font-semibold tracking-[-0.03em] leading-none ${
          accent ? 'text-[var(--color-accent-deep)]' : ''
        }`}
      >
        {value}
      </span>
      {hint && <span className="text-[11.5px] text-[var(--color-faint)] mt-1">{hint}</span>}
    </GlassCard>
  )
}

export function StatusBadge({
  state,
  label,
}: {
  state: 'valid' | 'invalid' | 'unknown' | 'checking'
  label?: string
}) {
  const styles: Record<string, string> = {
    valid: 'bg-[rgba(52,168,83,0.12)] text-[#1f7a3a] border-[rgba(52,168,83,0.22)]',
    invalid: 'bg-[rgba(229,72,77,0.1)] text-[#b4292e] border-[rgba(229,72,77,0.22)]',
    unknown: 'bg-[rgba(110,110,115,0.09)] text-[var(--color-muted)] border-[rgba(110,110,115,0.16)]',
    checking: 'bg-[rgba(255,122,26,0.1)] text-[var(--color-accent-deep)] border-[rgba(255,122,26,0.24)]',
  }
  const dots: Record<string, string> = {
    valid: 'bg-[var(--color-positive)]',
    invalid: 'bg-[var(--color-negative)]',
    unknown: 'bg-[var(--color-faint)]',
    checking: 'bg-[var(--color-accent)] animate-pulse-dot',
  }
  const labels: Record<string, string> = {
    valid: '可用',
    invalid: '不可用',
    unknown: '未测试',
    checking: '测试中',
  }
  return (
    <span
      className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-[11.5px] font-medium border ${styles[state]}`}
    >
      <span className={`w-1.5 h-1.5 rounded-full ${dots[state]}`} />
      {label || labels[state]}
    </span>
  )
}

export function EmptyState({
  title,
  description,
  action,
}: {
  title: string
  description?: string
  action?: ReactNode
}) {
  return (
    <GlassCard className="p-12 text-center flex flex-col items-center gap-2">
      <div className="w-12 h-12 rounded-[16px] glass-inset flex items-center justify-center text-[var(--color-faint)] mb-2">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" className="w-6 h-6">
          <circle cx="11" cy="11" r="7" />
          <path d="M20 20l-3.5-3.5" />
        </svg>
      </div>
      <div className="text-[15px] font-medium">{title}</div>
      {description && (
        <div className="text-[13px] text-[var(--color-muted)] max-w-sm">{description}</div>
      )}
      {action && <div className="mt-3">{action}</div>}
    </GlassCard>
  )
}
