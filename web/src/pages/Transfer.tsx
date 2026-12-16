import { useCallback, useEffect, useRef, useState } from 'react'
import { api, ApiError, ImportResult, StatusData } from '../lib/api'
import { GlassCard } from '../components/ui'

export default function TransferPage({ token }: { token: string }) {
  const [status, setStatus] = useState<StatusData | null>(null)
  const [content, setContent] = useState('')
  const [target, setTarget] = useState('')
  const [exportState, setExportState] = useState('active')
  const [replace, setReplace] = useState(false)
  const [importing, setImporting] = useState(false)
  const [result, setResult] = useState<ImportResult | null>(null)
  const [message, setMessage] = useState('')
  const [error, setError] = useState('')
  const [dragging, setDragging] = useState(false)
  const fileRef = useRef<HTMLInputElement>(null)

  const loadStatus = useCallback(async () => {
    try {
      const res = await api.status(token)
      setStatus(res.data || null)
      if (!target && res.data?.writable_sources?.length) {
        setTarget(res.data.writable_sources.includes('manual:default') ? 'manual:default' : res.data.writable_sources[0])
      }
    } catch (e) {
      setError(e instanceof ApiError ? e.message : '加载状态失败')
    }
  }, [token, target])

  useEffect(() => {
    loadStatus()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const lineCount = content
    .split('\n')
    .map((l) => l.trim())
    .filter((l) => l && !l.startsWith('#')).length

  const readFile = (file: File) => {
    const reader = new FileReader()
    reader.onload = () => {
      const text = String(reader.result || '')
      setContent((prev) => (prev && !prev.endsWith('\n') ? `${prev}\n${text}` : prev + text))
    }
    reader.readAsText(file)
  }

  const submitImport = async () => {
    if (!content.trim() || importing) return
    setImporting(true)
    setError('')
    setMessage('')
    setResult(null)
    try {
      const res = await api.importProxies(token, content, target, replace)
      setResult(res.data || null)
      setMessage(res.message || '导入完成')
      setContent('')
      loadStatus()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : '导入失败')
    } finally {
      setImporting(false)
    }
  }

  const downloadExport = () => {
    const url = api.exportURL(token, '', exportState)
    const a = document.createElement('a')
    a.href = url
    a.download = 'proxyflow-export.txt'
    document.body.appendChild(a)
    a.click()
    a.remove()
  }

  const copyExport = async () => {
    try {
      const res = await fetch(api.exportURL(token, '', exportState))
      const text = await res.text()
      if (!res.ok) throw new Error('导出失败')
      await navigator.clipboard.writeText(text)
      setMessage(`已复制 ${text.trim() ? text.trim().split('\n').length : 0} 个代理到剪贴板`)
    } catch {
      setError('复制失败，请使用下载导出')
    }
  }

  return (
    <div className="space-y-6 animate-rise">
      {error && (
        <div className="glass rounded-[18px] px-4 py-3 text-[13px] text-[var(--color-negative)]">
          {error}
        </div>
      )}
      {message && (
        <div className="glass rounded-[18px] px-4 py-3 text-[13px] text-[#1f7a3a]">
          {message}
        </div>
      )}

      <div className="grid lg:grid-cols-2 gap-5">
        {/* 导入 */}
        <GlassCard className="p-6 flex flex-col gap-4">
          <div>
            <h2 className="text-[17px] font-semibold tracking-[-0.02em]">导入代理</h2>
            <p className="text-[12.5px] text-[var(--color-muted)] mt-1">
              每行一个代理，支持 <span className="mono">http(s)://</span> 与{' '}
              <span className="mono">socks5://</span>，空行与 # 注释会被忽略。导入结果持久保存，原始文件保留。
            </p>
          </div>

          <div
            onDragOver={(e) => {
              e.preventDefault()
              setDragging(true)
            }}
            onDragLeave={() => setDragging(false)}
            onDrop={(e) => {
              e.preventDefault()
              setDragging(false)
              const file = e.dataTransfer.files?.[0]
              if (file) readFile(file)
            }}
            className={`rounded-[18px] transition-all ${
              dragging ? 'ring-2 ring-[rgba(255,122,26,0.5)]' : ''
            }`}
          >
            <textarea
              value={content}
              onChange={(e) => setContent(e.target.value)}
              placeholder={'http://user:pass@host:8080\nsocks5://host:1080\n# 也可以把 txt 文件拖到这里'}
              rows={10}
              spellCheck={false}
              className="input-glass mono !text-[12.5px] !leading-relaxed resize-y min-h-[200px]"
            />
          </div>

          <div className="flex items-center justify-between text-[12px] text-[var(--color-faint)]">
            <span>待导入 {lineCount} 行</span>
            <button
              onClick={() => fileRef.current?.click()}
              className="text-[var(--color-accent-deep)] font-medium hover:underline cursor-pointer"
            >
              选择文件
            </button>
            <input
              ref={fileRef}
              type="file"
              accept=".txt,text/plain"
              className="hidden"
              onChange={(e) => {
                const file = e.target.files?.[0]
                if (file) readFile(file)
                e.target.value = ''
              }}
            />
          </div>

          <div className="space-y-2">
            <label className="text-[12px] font-medium text-[var(--color-muted)]">导入分组</label>
            <select
              aria-label="导入分组"
              value={target}
              onChange={(e) => setTarget(e.target.value)}
              className="input-glass cursor-pointer mono !text-[12.5px]"
              disabled={!status?.writable_sources?.length}
            >
              {(status?.writable_sources || []).map((file) => (
                <option key={file} value={file}>
                  {file === 'manual:default' ? '默认分组' : file}
                </option>
              ))}
            </select>
            {!status?.writable_sources?.length && (
              <p className="text-[12px] text-[var(--color-negative)]">
                正在加载可写数据库分组。
              </p>
            )}
          </div>

          <label className="flex items-center gap-2.5 text-[13px] cursor-pointer select-none">
            <input
              type="checkbox"
              checked={replace}
              onChange={(e) => setReplace(e.target.checked)}
              className="accent-[#ff6a00] w-4 h-4"
            />
            替换该分组成员（其他分组与剔除记录保留）
          </label>

          <button
            onClick={submitImport}
            disabled={!content.trim() || importing || !status?.writable_sources?.length}
            className="btn-primary w-full"
          >
            {importing ? '正在导入…' : replace ? '替换导入' : '追加导入'}
          </button>

          {result && (
            <p className="text-[12px] text-[var(--color-muted)]">已剔除或移除的 {result.Suppressed} 项保持原状态，可在代理管理中显式恢复。</p>
          )}
          {result && (
            <div className="glass-inset rounded-[16px] p-4 grid grid-cols-3 gap-3 text-center">
              <div>
                <div className="text-[20px] font-semibold text-[var(--color-accent-deep)]">
                  {result.Added}
                </div>
                <div className="text-[11px] text-[var(--color-muted)] mt-0.5">新导入</div>
              </div>
              <div>
                <div className="text-[20px] font-semibold">{result.Duplicates}</div>
                <div className="text-[11px] text-[var(--color-muted)] mt-0.5">已存在</div>
              </div>
              <div>
                <div className="text-[20px] font-semibold">{result.Invalid}</div>
                <div className="text-[11px] text-[var(--color-muted)] mt-0.5">无效行</div>
              </div>
            </div>
          )}
        </GlassCard>

        {/* 导出 */}
        <GlassCard className="p-6 flex flex-col gap-4 h-fit">
          <div>
            <h2 className="text-[17px] font-semibold tracking-[-0.02em]">导出代理</h2>
            <p className="text-[12.5px] text-[var(--color-muted)] mt-1">
              导出所选状态中的全部代理（含协议与认证信息），每行一个。
            </p>
          </div>

          <div className="glass-inset rounded-[18px] p-5 flex items-center justify-between">
            <div>
              <div className="text-[28px] font-semibold tracking-[-0.03em] leading-none text-[var(--color-accent-deep)]">
                {status?.pool_size ?? '—'}
              </div>
              <div className="text-[12px] text-[var(--color-muted)] mt-1.5">当前代理池数量</div>
            </div>
            <div className="text-right text-[12px] text-[var(--color-faint)] space-y-1">
              <div>{status?.writable_sources?.length || 0} 个可写分组</div>
              <div>
                {Math.max(0, (status?.sources?.length || 0) - (status?.writable_sources?.length || 0))}{' '}
                个远程列表
              </div>
            </div>
          </div>

          <select aria-label="导出状态" className="input-glass" value={exportState} onChange={(e) => setExportState(e.target.value)}>
            <option value="active">活动代理</option><option value="failed">已剔除代理</option><option value="deleted">已移除代理</option>
          </select>
          <div className="flex gap-2.5">
            <button onClick={downloadExport} className="btn-primary flex-1">
              下载 .txt
            </button>
            <button onClick={copyExport} className="btn-ghost flex-1">
              复制到剪贴板
            </button>
          </div>

          <p className="text-[11.5px] text-[var(--color-faint)] leading-relaxed">
            导出内容包含上游代理的真实认证凭据，请妥善保管。
          </p>
        </GlassCard>
      </div>
    </div>
  )
}
