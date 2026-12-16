import { useEffect, useRef, useState } from 'react'
import { api, ApiError, ProxyItem, ProxyListParams } from '../lib/api'
import { useProxyPage } from '../lib/useProxyPage'
import { useProxySelection } from '../lib/useProxySelection'
import { useBatchCheck } from '../lib/useBatchCheck'
import { flagEmoji, regionName } from '../lib/format'
import { EmptyState, GlassCard, StatusBadge } from '../components/ui'
import Pagination from '../components/Pagination'
import ProxyBulkActions, { ProxyCheckbox } from '../components/ProxyBulkActions'

export default function RegionsPage({ token }: { token: string }) {
  const [params, setParams] = useState<ProxyListParams>({ page: 1, pageSize: 20, country: '' })
  const country = params.country || ''
  const { data, loading, error, setError, load } = useProxyPage(token, params, 'regions')
  const loadRef = useRef(load)
  useEffect(() => { loadRef.current = load }, [load])
  const setCountry = (country: string) => setParams((prev) => ({ ...prev, country, page: 1 }))
  const [testingUrl, setTestingUrl] = useState('')
  const selection = useProxySelection(JSON.stringify([token, country]))
  const batchCheck = useBatchCheck(token, load, setError)

  const testSelected = async () => {
    try {
      setError('')
      await batchCheck.start([...selection.selected])
    } catch (e) {
      setError(e instanceof ApiError ? e.message : '启动测活失败')
    }
  }

  const testOne = async (item: ProxyItem) => {
    setTestingUrl(item.url)
    try {
      await api.testProxy(token, item.url)
      await loadRef.current()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : '测试失败')
    } finally {
      setTestingUrl('')
    }
  }

  const entries = data ? Object.entries(data.counts).sort((a, b) => b[1] - a[1]) : []

  return (
    <div className="space-y-6 animate-rise">
      {error && (
        <div className="glass rounded-[18px] px-4 py-3 text-[13px] text-[var(--color-negative)]">
          {error}
        </div>
      )}

      <GlassCard className="p-5 sm:p-6">
        <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
          <div>
            <h2 className="text-[16px] font-semibold tracking-[-0.02em]">地区分布</h2>
            <p className="text-[12.5px] text-[var(--color-muted)] mt-1">
              地区信息来自代理测活时探测的出口位置，点击地区即可筛选。
            </p>
          </div>
          <button
            onClick={async () => {
              try {
                await api.clearGeo(token)
                setCountry('')
              } catch (e) {
                setError(e instanceof ApiError ? e.message : '清空缓存失败')
              }
            }}
            className="btn-ghost !py-2 !px-4 !text-[12.5px]"
          >
            清空地区缓存
          </button>
        </div>

        {entries.length === 0 && !loading && (
          <div className="glass-inset rounded-[18px] p-6 mt-5 text-center text-[13px] text-[var(--color-muted)]">
            暂无地区数据，请先在「概览」或「代理管理」执行一键测活。
          </div>
        )}
        <div className="flex flex-wrap gap-2 mt-5">
          <button
            onClick={() => setCountry('')}
            className={`px-3.5 py-2 rounded-full text-[12.5px] font-medium border transition-all cursor-pointer ${
              country === ''
                ? 'bg-gradient-to-b from-[#ff8f3a] to-[#ff6a00] text-white border-white/40 shadow-[0_8px_18px_-8px_rgba(255,106,0,0.6)]'
                : 'bg-white/60 text-[var(--color-muted)] border-white/70 hover:bg-white/85 hover:text-[var(--color-ink)]'
            }`}
          >
            全部
          </button>
          {entries.map(([code, count]) => (
            <button
              key={code}
              onClick={() => setCountry(code)}
              className={`inline-flex items-center gap-1.5 px-3.5 py-2 rounded-full text-[12.5px] font-medium border transition-all cursor-pointer ${
                country === code
                  ? 'bg-gradient-to-b from-[#ff8f3a] to-[#ff6a00] text-white border-white/40 shadow-[0_8px_18px_-8px_rgba(255,106,0,0.6)]'
                  : 'bg-white/60 text-[var(--color-muted)] border-white/70 hover:bg-white/85 hover:text-[var(--color-ink)]'
              }`}
            >
              <span>{flagEmoji(code)}</span>
              {regionName(code)}
              <span className={country === code ? 'text-white/80' : 'text-[var(--color-faint)]'}>
                {count}
              </span>
            </button>
          ))}
          {data && data.unknown > 0 && (
            <button
              onClick={() => setCountry('__unknown__')}
              className={`inline-flex items-center gap-1.5 px-3.5 py-2 rounded-full text-[12.5px] cursor-pointer ${country === '__unknown__' ? 'bg-[var(--color-accent)] text-white' : 'text-[var(--color-muted)] glass-inset'}`}
            >
              🌐 未识别 {data.unknown}
            </button>
          )}
        </div>
      </GlassCard>

      <ProxyBulkActions items={data?.proxies || []} selection={selection} loading={loading}
        busy={batchCheck.busy || Boolean(testingUrl)} batch={batchCheck.batch} onTest={testSelected} />

      {loading ? (
        <GlassCard className="p-12 text-center text-[13px] text-[var(--color-muted)]">
          正在加载…
        </GlassCard>
      ) : data && data.proxies.length === 0 ? (
        <EmptyState
          title={country === '__unknown__' ? '暂无未识别地区的代理' : country ? `${regionName(country)} 暂无代理` : '暂无代理'}
          description={country ? '尝试选择其他地区，或先执行一键测活更新地区信息。' : '请先导入代理并执行测活。'}
        />
      ) : (
        <div className="space-y-1.5 sm:space-y-2.5">
          {data?.proxies.map((item) => {
            const tested = item.test
            return (
              <GlassCard key={item.url} className={`proxy-row px-4 sm:px-5 py-3.5 flex flex-col sm:flex-row sm:items-center gap-3 ${selection.selected.has(item.url) ? 'ring-1 ring-[rgba(255,122,26,0.4)]' : ''}`}>
                <div className="proxy-row-leading flex items-center gap-3 shrink-0">
                  <label className="proxy-row-select inline-flex shrink-0">
                    <ProxyCheckbox checked={selection.selected.has(item.url)}
                      onChange={() => selection.toggle(item.url)}
                      label={`选择代理 ${item.username ? `${item.username} · ` : ''}${item.host}`} />
                  </label>
                  <span className="proxy-row-flag shrink-0 text-[20px] leading-none" title={item.geo?.country}>
                    {flagEmoji(item.geo?.country || '')}
                  </span>
                </div>
                <div className="min-w-0 flex-1">
                  <div className="proxy-row-address mono text-[13px] truncate" title={item.url}>
                    {item.url}
                  </div>
                  <div className="proxy-row-meta flex flex-wrap items-center gap-x-3 gap-y-1 mt-1 text-[11.5px] text-[var(--color-faint)]">
                    <span>
                      {item.geo?.country ? regionName(item.geo.country) : '未知地区'}
                      {item.geo?.region ? ` · ${item.geo.region}` : ''}
                      {item.geo?.city ? ` · ${item.geo.city}` : ''}
                    </span>
                    {item.geo?.ip && <span className="mono">{item.geo.ip}</span>}
                  </div>
                </div>
                <div className="proxy-row-actions flex items-center gap-2.5 shrink-0">
                  {testingUrl === item.url ? (
                    <StatusBadge state="checking" />
                  ) : tested ? (
                    <>
                      <StatusBadge state={tested.valid ? 'valid' : 'invalid'} />
                      <span className="text-[12px] text-[var(--color-muted)] tabular-nums">
                        {tested.latencyMs}ms
                      </span>
                    </>
                  ) : (
                    <StatusBadge state="unknown" />
                  )}
                  <button
                    onClick={() => testOne(item)}
                    disabled={Boolean(testingUrl) || batchCheck.busy}
                    className="btn-ghost !py-1.5 !px-3.5 !text-[12.5px]"
                  >
                    {testingUrl === item.url ? '测试中…' : '测试'}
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
        onPageSizeChange={(pageSize) => setParams((prev) => ({ ...prev, pageSize, page: 1 }))}
      />
    </div>
  )
}
