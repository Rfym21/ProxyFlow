import { FormEvent, useState } from 'react'

interface LoginPageProps {
  onLogin: (key: string) => void
}

export default function LoginPage({ onLogin }: LoginPageProps) {
  const [key, setKey] = useState('')
  const [error, setError] = useState('')
  const [checking, setChecking] = useState(false)

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (!key.trim() || checking) return
    setChecking(true)
    setError('')
    try {
      const res = await fetch('/api/status', {
        headers: { 'X-API-Key': key.trim() },
      })
      if (res.status === 401) {
        setError('API 密钥无效，请重新输入')
        return
      }
      if (!res.ok) {
        setError(`服务暂时不可用（HTTP ${res.status}）`)
        return
      }
      onLogin(key.trim())
    } catch {
      setError('无法连接到 API 服务')
    } finally {
      setChecking(false)
    }
  }

  return (
    <div className="min-h-screen flex items-center justify-center px-5">
      <div className="glass-strong rounded-[32px] w-full max-w-[400px] p-9 sm:p-11 animate-rise">
        <div className="flex flex-col items-center text-center gap-4 mb-8">
          <div className="w-14 h-14 rounded-[18px] flex items-center justify-center bg-gradient-to-b from-[#ff9a4d] to-[#ff6a00] shadow-[0_12px_28px_-10px_rgba(255,106,0,0.7)]">
            <svg viewBox="0 0 24 24" fill="none" stroke="white" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className="w-7 h-7">
              <path d="M4 12h16M12 4v16" />
              <circle cx="12" cy="12" r="3" fill="white" stroke="none" />
            </svg>
          </div>
          <div>
            <h1 className="text-[22px] font-semibold tracking-[-0.02em]">ProxyFlow 控制台</h1>
            <p className="text-[13px] text-[var(--color-muted)] mt-1.5">
              输入 API 密钥以访问代理池管理
            </p>
          </div>
        </div>

        <form onSubmit={submit} className="space-y-3">
          <input
            type="password"
            autoFocus
            value={key}
            onChange={(e) => setKey(e.target.value)}
            placeholder="API_KEY"
            className="input-glass mono !text-[15px] !py-3 text-center tracking-[0.12em]"
          />
          {error && (
            <p className="text-[12.5px] text-[var(--color-negative)] text-center">{error}</p>
          )}
          <button type="submit" disabled={!key.trim() || checking} className="btn-primary w-full !py-3">
            {checking ? '正在验证…' : '进入控制台'}
          </button>
        </form>

        <p className="text-[11.5px] text-[var(--color-faint)] text-center mt-5">
          密钥与服务端 API_KEY 一致，仅保存在本机浏览器
        </p>
      </div>
    </div>
  )
}
