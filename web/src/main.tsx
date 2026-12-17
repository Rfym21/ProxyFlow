import { useEffect, useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom'
import './index.css'
import Shell from './components/Shell'
import LoginPage from './pages/Login'
import OverviewPage from './pages/Overview'
import ProxiesPage from './pages/Proxies'
import RegionsPage from './pages/Regions'
import SettingsPage from './pages/Settings'
import TransferPage from './pages/Transfer'
import ExtractPage from './pages/Extract'

export default function App() {
  const [token, setToken] = useState<string>(() => localStorage.getItem('pf_api_key') || '')
  const [authState, setAuthState] = useState<'loading' | 'ready' | 'login' | 'error'>('loading')
  const [retry, setRetry] = useState(0)
  const sessionGeneration = useRef(0)

  useEffect(() => {
    const expired = () => { sessionGeneration.current++; setAuthState('login') }
    const storageChanged = (event: StorageEvent) => {
      if (event.key === 'pf_api_key') { sessionGeneration.current++; setToken(event.newValue || '') }
    }
    window.addEventListener('pf-auth-expired', expired)
    window.addEventListener('storage', storageChanged)
    return () => {
      window.removeEventListener('pf-auth-expired', expired)
      window.removeEventListener('storage', storageChanged)
    }
  }, [])

  // 探测服务端是否需要 API_KEY，以及当前密钥是否有效
  useEffect(() => {
    let cancelled = false
    const probe = async () => {
      setAuthState('loading')
      try {
        const res = await fetch('/api/status', {
          headers: token ? { 'X-API-Key': token } : {},
        })
        if (cancelled) return
        if (res.ok) {
          const json = await res.json()
          if (!json.success) throw new Error('连接失败')
          setAuthState('ready')
        } else if (res.status === 401) {
          setAuthState('login')
        } else {
          setAuthState('error')
        }
      } catch {
        if (!cancelled) setAuthState('error')
      }
    }
    probe()
    return () => {
      cancelled = true
    }
  }, [token, retry])

  const handleLogin = (key: string) => {
    sessionGeneration.current++
    localStorage.setItem('pf_api_key', key)
    setToken(key)
    setAuthState('ready')
  }

  const handleLogout = () => {
    sessionGeneration.current++
    localStorage.removeItem('pf_api_key')
    setToken('')
  }

  const handleKeyRotation = (key: string, expectedGeneration: number) => {
    if (sessionGeneration.current !== expectedGeneration) return false
    sessionGeneration.current++
    localStorage.setItem('pf_api_key', key)
    setToken(key)
    setAuthState('ready')
    return true
  }

  // 首次探测中
  if (authState === 'loading' || authState === 'error') {
    return (
      <>
        <div className="app-backdrop" />
        <div className="min-h-screen flex flex-col gap-4 items-center justify-center text-sm text-[var(--color-muted)]">
          {authState === 'error' ? '无法连接到 API 服务' : '正在连接 ProxyFlow…'}
          {authState === 'error' && <button className="btn-ghost" onClick={() => setRetry((n) => n + 1)}>重新连接</button>}
        </div>
      </>
    )
  }

  // 服务端要求 API_KEY 且尚未登录
  if (authState === 'login') {
    return (
      <>
        <div className="app-backdrop" />
        <LoginPage onLogin={handleLogin} />
      </>
    )
  }

  return (
    <>
      <div className="app-backdrop" />
      <BrowserRouter key={token}>
        <Routes>
          <Route element={<Shell onLogout={handleLogout} token={token} />}>
            <Route path="/" element={<OverviewPage token={token} />} />
            <Route path="/proxies" element={<ProxiesPage token={token} />} />
            <Route path="/regions" element={<RegionsPage token={token} />} />
            <Route path="/settings" element={<SettingsPage token={token} onKeyChange={handleKeyRotation} getSessionGeneration={() => sessionGeneration.current} />} />
            <Route path="/transfer" element={<TransferPage token={token} />} />
            <Route path="/extract" element={<ExtractPage token={token} />} />
            <Route path="*" element={<Navigate to="/" replace />} />
          </Route>
        </Routes>
      </BrowserRouter>
    </>
  )
}

createRoot(document.getElementById('root')!).render(<App />)
