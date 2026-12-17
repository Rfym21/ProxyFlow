import { useEffect, useState } from 'react'
import { GlassCard } from '../components/ui'

// Remote HTTP origins may not expose navigator.clipboard.
async function copyText(text: string) {
  if (navigator.clipboard) {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch {
      // The browser may still allow a user-initiated selection copy.
    }
  }
  const previous = document.activeElement
  const field = document.createElement('textarea')
  field.value = text
  field.readOnly = true
  field.style.cssText = 'position:fixed;top:0;left:0;opacity:0;pointer-events:none'
  document.body.append(field)
  try {
    field.select()
    return document.execCommand('copy')
  } catch {
    return false
  } finally {
    field.remove()
    if (previous instanceof HTMLElement) previous.focus({ preventScroll: true })
  }
}

function CopyButton({ text, label, primary }: { text: string; label: string; primary?: boolean }) {
  const [feedback, setFeedback] = useState('')
  useEffect(() => {
    if (!feedback) return
    const timer = window.setTimeout(() => setFeedback(''), 2500)
    return () => window.clearTimeout(timer)
  }, [feedback])

  return (
    <button type="button" className={primary ? 'btn-primary' : 'btn-ghost'}
      disabled={!text} aria-live="polite"
      onClick={async () => setFeedback(await copyText(text) ? '已复制' : '请手动复制')}>
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" className="size-4" aria-hidden="true">
        <rect x="8" y="8" width="13" height="13" rx="3" />
        <path d="M15 5V4a1 1 0 0 0-1-1H6a3 3 0 0 0-3 3v8a1 1 0 0 0 1 1h1" />
      </svg>
      {feedback || label}
    </button>
  )
}

const endpoint = '/api/get-proxy'
const maxCount = 1000

export default function ExtractPage({ token }: { token: string }) {
  const [count, setCount] = useState('1')
  const [check, setCheck] = useState(false)
  const [reveal, setReveal] = useState(false)
  const valid = /^[1-9]\d*$/.test(count) && Number(count) <= maxCount
  const url = new URL(endpoint, window.location.origin)
  url.searchParams.set('number', count)
  url.searchParams.set('check', String(check))
  const curl = valid ? `curl -sS -H "X-API-Key: $API_KEY" '${url.href}'` : ''
  const maskedLink = url.href + '&key=••••••••'
  url.searchParams.set('key', token)
  const link = valid ? url.href : ''
  const example = {
    success: true,
    data: [{ proxy: 'socks5://192.0.2.1:1080', checked: check, valid: check || undefined }],
  }

  return (
    <div className="animate-rise grid items-start gap-5 lg:grid-cols-2">
      <GlassCard strong className="min-w-0 p-5 sm:p-7">
        <h2 className="text-[18px] font-semibold">生成提取链接</h2>
        <div className="mt-5 flex flex-wrap items-center justify-end gap-2">
          <label htmlFor="extract-number" className="mr-auto text-sm font-medium">提取数量</label>
          <input id="extract-number" type="text" inputMode="numeric" value={count}
            aria-invalid={!valid} aria-describedby={valid ? undefined : 'count-error'}
            onChange={e => setCount(e.target.value)}
            className="input-glass mono !w-16 !px-2 !py-2 text-center" />
          <div className="flex gap-0.5 rounded-full glass-inset p-1">
            {['1', '5', '10', '50'].map(n => (
              <button key={n} aria-pressed={count === n} onClick={() => setCount(n)}
                className="min-w-8 cursor-pointer rounded-full px-1.5 py-1.5 text-[13px] tabular-nums text-muted hover:bg-white/60 aria-pressed:bg-white aria-pressed:text-accent-deep aria-pressed:shadow-sm">
                {n}
              </button>
            ))}
          </div>
        </div>
        {!valid && <p id="count-error" role="alert" className="mt-2 text-xs text-negative">请输入 1 到 {maxCount} 之间的整数。</p>}
        <div className="mt-5 flex items-center justify-between gap-4">
          <label htmlFor="extract-check" className="text-sm font-medium cursor-pointer">提取前测活</label>
          <button type="button" id="extract-check" role="switch" aria-checked={check}
            aria-describedby="check-hint" onClick={() => setCheck(!check)}
            className="flex w-11 shrink-0 cursor-pointer rounded-full bg-black/15 p-0.5 transition-colors aria-checked:bg-accent">
            <span className={`size-6 rounded-full bg-white shadow-sm transition-transform ${check ? 'translate-x-4' : ''}`} />
          </button>
        </div>
        <p id="check-hint" className="mt-2 text-[13px] leading-relaxed text-muted">
          {check ? '调用链接时只返回通过检测的代理，检测失败的代理会从可用池中剔除。' : '直接返回代理地址，不检测可用性。开启后，调用时会剔除检测失败的代理。'}
        </p>
        <div className="mt-6 border-t border-black/5 pt-5">
          <div className="flex items-center justify-between gap-2">
            <h3 className="text-sm font-medium">提取链接</h3>
            <button className="cursor-pointer py-1 text-[13px] text-accent-deep" aria-pressed={reveal}
              onClick={() => setReveal(!reveal)}>{reveal ? '隐藏密钥' : '显示密钥'}</button>
          </div>
          <code className="mono glass-inset mt-2 block select-all break-all rounded-2xl p-4 text-[13px] leading-6">
            {valid ? (reveal ? link : maskedLink) : '请先修正提取数量'}
          </code>
          <p className="mt-3 text-xs leading-relaxed text-muted">复制的链接含完整管理密钥，请勿分享。生成和复制不会发起请求。</p>
          <div className="mt-5 grid">
            <CopyButton key={count + String(check)} primary label="复制链接" text={link} />
          </div>
        </div>
        <div className="mt-6 space-y-2 border-t border-black/5 pt-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="text-sm font-semibold">命令行调用</h3>
            <CopyButton key={curl} label="复制 cURL" text={curl} />
          </div>
          <p className="text-[13px] leading-relaxed text-muted">先在终端设置 <code>API_KEY</code> 环境变量，再运行命令。</p>
          <code className="mono glass-inset block select-all [overflow-wrap:anywhere] rounded-2xl p-3.5 text-xs leading-5">{curl || '请先修正提取数量'}</code>
        </div>
      </GlassCard>
      <GlassCard className="min-w-0 space-y-5 p-5 sm:p-7">
        <h2 className="text-[18px] font-semibold">API 使用说明</h2>
        <div className="flex items-center gap-2.5">
          <span className="mono rounded-lg bg-orange-100/80 px-2 py-1 text-xs font-semibold text-orange-800">GET</span>
          <code className="mono text-sm">{endpoint}</code>
        </div>
        <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-3 text-[13px] leading-relaxed">
          <dt className="mono">key</dt>
          <dd className="text-muted">控制台的 API 密钥。也可通过 <code>X-API-Key</code> 请求头传入，链接中的密钥优先。</dd>
          <dt className="mono">number</dt>
          <dd className="text-muted">请求数量，默认 1 条。实际返回数量可能少于请求数量。</dd>
          <dt className="mono">check</dt>
          <dd className="text-muted">默认 <code>false</code>。设为 <code>true</code> 时只返回测活通过的代理。</dd>
        </dl>
        <div className="space-y-2 border-t border-black/5 pt-5">
          <h3 className="text-sm font-semibold">返回示例 · 单条</h3>
          <pre className="mono glass-inset whitespace-pre-wrap [overflow-wrap:anywhere] rounded-2xl p-3.5 text-xs leading-5">{JSON.stringify(example, null, 2)}</pre>
          <p className="text-[13px] leading-relaxed text-muted">从 <code>data[].proxy</code> 读取地址。没有可用代理时，<code>success</code> 为 <code>false</code>，原因见 <code>message</code>。密钥无效时返回 HTTP 401。</p>
        </div>
      </GlassCard>
    </div>
  )
}
