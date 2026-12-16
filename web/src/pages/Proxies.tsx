import { useEffect, useRef, useState } from 'react'
import { api, ApiError, ProxyListParams } from '../lib/api'
import { useProxyPage } from '../lib/useProxyPage'
import { useProxySelection } from '../lib/useProxySelection'
import { useBatchCheck } from '../lib/useBatchCheck'
import { flagEmoji, regionName, timeAgo } from '../lib/format'
import { EmptyState, GlassCard, StatusBadge } from '../components/ui'
import Pagination from '../components/Pagination'
import ProxyBulkActions, { ProxyCheckbox } from '../components/ProxyBulkActions'

interface TestState {
  status: 'testing' | 'error'
  error?: string
}

export default function ProxiesPage({ token }: { token: string }) {
  const [query, setQuery] = useState('')
  const [params, setParams] = useState<ProxyListParams>({ page: 1, pageSize: 20 })
  const { data, loading, error, setError, load } = useProxyPage(token, params, 'proxies')
  const items = data?.proxies || []
  const total = data?.poolTotal || 0
  const regions = Object.keys(data?.counts || {}).sort()
  const loadRef = useRef(load)
  useEffect(() => { loadRef.current = load }, [load])
  const [changing, setChanging] = useState(false)
  const active = !params.state || params.state === 'active'
  const [tests, setTests] = useState<Record<string, TestState>>({})
  const selection = useProxySelection(JSON.stringify([token, params.q, params.type, params.country, params.status, params.source, params.state]))
  const batchCheck = useBatchCheck(token, load, setError)
  const batchRunning = batchCheck.busy

  const updateFilter = (values: ProxyListParams) => setParams((prev) => ({ ...prev, ...values, page: 1 }))

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setParams((prev) => (prev.q || '') === query.trim() ? prev : { ...prev, q: query.trim(), page: 1 })
    }, 300)
    return () => window.clearTimeout(timer)
  }, [query])

  const startCheck = async (selected = false) => {
    try {
      setError('')
      setTests({})
      await batchCheck.start(selected ? [...selection.selected] : undefined)
    } catch (e) {
      setError(e instanceof ApiError ? e.message : '启动测活失败')
    }
  }

  const changeSelected = async () => {
    setChanging(true)
    try {
      await api.changeState(token, [...selection.selected], active ? 'delete' : 'restore')
      selection.clear()
      await loadRef.current()
    } catch (e) { setError(e instanceof ApiError ? e.message : '保存状态失败') }
    finally { setChanging(false) }
  }

  const testOne = async (proxyURL: string) => {
    setTests((prev) => ({ ...prev, [proxyURL]: { status: 'testing' } }))
    try {
      await api.testProxy(token, proxyURL)
      setTests((prev) => {
        const next = { ...prev }
        delete next[proxyURL]
        return next
      })
      await loadRef.current()
    } catch (e) {
      setTests((prev) => ({
        ...prev,
        [proxyURL]: {
          status: 'error',
          error: e instanceof ApiError ? e.message : '测试失败',
        },
      }))
    }
  }

  return (
    <div className="space-y-5 animate-rise">
      {error && (
        <div className="glass rounded-[18px] px-4 py-3 text-[13px] text-[var(--color-negative)]">
          {error}
        </div>
      )}

      {/* 工具栏 */}
      <GlassCard className="p-4 sm:p-5">
        <div className="flex flex-col gap-3">
          <div className="relative flex-1 min-w-[200px]">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" className="w-4 h-4 absolute left-3.5 top-1/2 -translate-y-1/2 text-[var(--color-faint)]">
              <circle cx="11" cy="11" r="7" />
              <path d="M20 20l-3.5-3.5" />
            </svg>
            <input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="搜索地址或主机…"
              aria-label="搜索代理"
              className="input-glass !pl-10"
            />
          </div>

          <div className="flex flex-wrap gap-2 items-center">
            <Segmented
              value={params.type || 'all'}
              onChange={(type) => updateFilter({ type })}
              options={[
                { value: 'all', label: '全部' },
                { value: 'http', label: 'HTTP' },
                { value: 'socks5', label: 'SOCKS5' },
              ]}
            />
            <select
              aria-label="按地区筛选"
              value={params.country || ''}
              onChange={(e) => updateFilter({ country: e.target.value })}
              className="input-glass !w-auto !py-2 cursor-pointer"
            >
              <option value="">全部地区</option>
              {regions.map((code) => (
                <option key={code} value={code}>
                  {flagEmoji(code)} {regionName(code)}
                </option>
              ))}
              <option value="__unknown__">未知地区</option>
            </select>
            <select aria-label="按持久状态筛选" value={params.state || 'active'} onChange={(e) => updateFilter({ state: e.target.value })} className="input-glass !w-auto !py-2 cursor-pointer">
              <option value="active">活动代理</option><option value="failed">已剔除</option><option value="deleted">已移除</option>
            </select>
            <select
              aria-label="按状态筛选"
              value={params.status || ''}
              onChange={(e) => updateFilter({ status: e.target.value })}
              className="input-glass !w-auto !py-2 cursor-pointer"
            >
              <option value="">全部状态</option>
              <option value="valid">可用</option>
              <option value="invalid">不可用</option>
              <option value="unknown">未测试</option>
            </select>
            <select
              aria-label="按来源筛选"
              value={params.source || ''}
              onChange={(e) => updateFilter({ source: e.target.value })}
              className="input-glass !w-auto max-w-[180px] !py-2 cursor-pointer"
            >
              <option value="">全部来源</option>
              {data?.sources.map((source) => <option key={source} value={source}>{shortSource(source)}</option>)}
            </select>
            <button
              onClick={() => void startCheck()}
              disabled={batchRunning || total === 0}
              className="btn-primary !py-2 !px-4 !text-[13px]"
            >
              {batchRunning ? '测活中…' : '一键测活'}
            </button>
            <button onClick={load} className="btn-ghost !py-2 !px-4 !text-[13px]">
              刷新
            </button>
          </div>
        </div>
        <div className="flex flex-wrap gap-2 items-center justify-between mt-3 text-[12px] text-[var(--color-faint)]">
          <span>
            活动池 {total} 个代理，当前状态匹配 {data?.total || 0} 个
          </span>
          <span>单个测试不会自动移除失效代理</span>
        </div>
      </GlassCard>

      <ProxyBulkActions items={items} selection={selection} loading={loading}
        busy={changing || batchRunning || Object.values(tests).some((test) => test.status === 'testing')}
        batch={batchCheck.batch} onTest={() => startCheck(true)} allowTest={active} onChangeState={changeSelected} stateAction={active ? '移除所选' : '恢复所选'} />

      {loading ? (
        <GlassCard className="p-12 text-center text-[13px] text-[var(--color-muted)]">
          正在加载代理列表…
        </GlassCard>
      ) : items.length === 0 ? (
        <EmptyState
          title={total === 0 ? '代理池为空' : '没有匹配的代理'}
          description={total === 0 ? '前往「导入导出」页面添加代理。' : '调整搜索关键词或筛选条件再试试。'}
        />
      ) : (
        <div className="space-y-1.5 sm:space-y-2.5">
          {items.map((item) => {
            const test = tests[item.url]
            const result = item.test
            return (
              <GlassCard
                key={item.url}
                className={`proxy-row px-4 sm:px-5 py-3.5 flex flex-col sm:flex-row sm:items-center gap-3 ${selection.selected.has(item.url) ? 'ring-1 ring-[rgba(255,122,26,0.4)]' : ''}`}
              >
                <div className="proxy-row-leading flex items-center gap-3 shrink-0">
                  <label className="proxy-row-select inline-flex shrink-0">
                    <ProxyCheckbox checked={selection.selected.has(item.url)}
                      onChange={() => selection.toggle(item.url)}
                      label={`选择代理 ${item.username ? `${item.username} · ` : ''}${item.host}`} />
                  </label>
                  <span
                    className={`proxy-row-protocol shrink-0 px-2.5 py-1 rounded-full text-[11px] font-semibold uppercase tracking-wide border ${
                      item.type === 'socks5'
                        ? 'bg-[rgba(255,122,26,0.1)] text-[var(--color-accent-deep)] border-[rgba(255,122,26,0.22)]'
                        : 'bg-[rgba(31,31,35,0.05)] text-[var(--color-ink)] border-[rgba(31,31,35,0.1)]'
                    }`}
                  >
                    {item.scheme}
                  </span>
                </div>

                <div className="min-w-0 flex-1">
                  <div className="proxy-row-address mono text-[13px] truncate" title={item.url}>
                    {item.url}
                  </div>
                  <div className="proxy-row-meta flex flex-wrap items-center gap-x-3 gap-y-1 mt-1 text-[11.5px] text-[var(--color-faint)]">
                    <span>
                      来源：{item.sourceType === 'remote' ? '远程' : '分组'} ·{' '}
                      {shortSource(item.source)}
                    </span>
                    {item.geo?.country && (
                      <span>
                        {flagEmoji(item.geo.country)} {regionName(item.geo.country)}
                        {item.geo.city ? ` · ${item.geo.city}` : ''}
                      </span>
                    )}
                    {item.geo?.ip && <span className="mono">{item.geo.ip}</span>}
                  </div>
                </div>

                <div className="proxy-row-actions flex flex-wrap items-center gap-2.5 shrink-0">
                  {test?.status === 'testing' ? (
                    <StatusBadge state="checking" />
                  ) : test?.status === 'error' ? (
                    <span className="proxy-row-error truncate text-[12px] text-[var(--color-negative)]" title={test.error}>{test.error}</span>
                  ) : result ? (
                    <div className="proxy-row-result flex flex-wrap items-center gap-2">
                      <StatusBadge state={result.valid ? 'valid' : 'invalid'} />
                      <span className="text-[12px] text-[var(--color-muted)] tabular-nums">
                        {result.latencyMs}ms
                      </span>
                      {result.valid && result.country && (
                        <span className="hidden sm:inline text-[12px] text-[var(--color-muted)]">
                          {flagEmoji(result.country)} {regionName(result.country)}
                        </span>
                      )}
                      {!result.valid && result.error && (
                        <span
                          className="proxy-row-error text-[11.5px] text-[var(--color-negative)] max-w-[160px] truncate"
                          title={result.error}
                        >
                          {result.error}
                        </span>
                      )}
                      <span className="proxy-row-time text-[11px] text-[var(--color-faint)]">
                        {timeAgo(result.checkedAt)}
                      </span>
                    </div>
                  ) : (
                    <StatusBadge state="unknown" />
                  )}

                  <button
                    onClick={() => testOne(item.url)}
                    disabled={!active || test?.status === 'testing' || batchRunning}
                    className="btn-ghost !py-1.5 !px-3.5 !text-[12.5px]"
                  >
                    {test?.status === 'testing' ? '测试中…' : '测试'}
                  </button>
                </div>
              </GlassCard>
            )
          })}
        </div>
      )}
      <Pagination
        page={data?.page || params.page || 1} pageSize={data?.pageSize || params.pageSize || 20}
        total={data?.total || 0} totalPages={data?.totalPages || 0} loading={loading}
        onPageChange={(page) => setParams((prev) => ({ ...prev, page }))}
        onPageSizeChange={(pageSize) => updateFilter({ pageSize })}
      />
    </div>
  )
}

function Segmented<T extends string>({
  value,
  onChange,
  options,
}: {
  value: T
  onChange: (v: T) => void
  options: { value: T; label: string }[]
}) {
  return (
    <div className="glass-inset rounded-full p-1 flex gap-0.5">
      {options.map((opt) => (
        <button
          key={opt.value}
          onClick={() => onChange(opt.value)}
          className={`px-3 py-1.5 rounded-full text-[12.5px] font-medium transition-all cursor-pointer ${
            value === opt.value
              ? 'bg-white text-[var(--color-accent-deep)] shadow-[0_2px_8px_-3px_rgba(31,31,35,0.25)]'
              : 'text-[var(--color-muted)] hover:text-[var(--color-ink)]'
          }`}
        >
          {opt.label}
        </button>
      ))}
    </div>
  )
}

function shortSource(source: string): string {
  if (!source) return '未标注'
  if (source === 'manual:default') return '默认分组'
  if (source.startsWith('http://') || source.startsWith('https://')) {
    try {
      return new URL(source).host
    } catch {
      return source
    }
  }
  const parts = source.split('/')
  return parts[parts.length - 1] || source
}
