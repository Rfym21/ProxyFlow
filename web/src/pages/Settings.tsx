import { useEffect, useRef, useState } from 'react'
import { ApiError, SettingsData, settingsApi } from '../lib/api'
import { GlassCard } from '../components/ui'

export default function SettingsPage({ token, onKeyChange, getSessionGeneration }: { token: string; onKeyChange: (key: string, generation: number) => boolean; getSessionGeneration: () => number }) {
  const [data, setData] = useState<SettingsData | null>(null)
  const [urls, setUrls] = useState('')
  const [key, setKey] = useState('')
  const [password, setPassword] = useState('')
  const [changeKey, setChangeKey] = useState(false)
  const [changePassword, setChangePassword] = useState(false)
  const [saving, setSaving] = useState(false)
  const [notice, setNotice] = useState('')
  const [error, setError] = useState('')
  const loadGeneration = useRef(0)
  const load = async () => {
    const request = ++loadGeneration.current
    try { const result = await settingsApi.get(token); if (request === loadGeneration.current && result.data) { setData(result.data); setUrls(result.data.settings.proxyURLs.join('\n')); setError('') } }
    catch (e) { if (request === loadGeneration.current) setError(e instanceof ApiError ? e.message : '加载设置失败') }
  }
  useEffect(() => { void load(); return () => { loadGeneration.current++ } }, [token])
  const update = (field: string, value: unknown) => setData(prev => prev ? { ...prev, settings: { ...prev.settings, [field]: value } } : prev)
  const save = async () => {
    if (!data) return
    const session = getSessionGeneration()
    setSaving(true); setNotice(''); setError('')
    try {
      const result = await settingsApi.save(token, data.revision, { ...data.settings, proxyURLs: urls.split('\n').map(v => v.trim()).filter(Boolean) }, changeKey ? key : undefined, changePassword ? password : undefined)
      if (getSessionGeneration() !== session) return
      // A completed save supersedes every settings GET that started earlier.
      loadGeneration.current++
      // Update browser authentication only after a successful commit; remounting the
      // shell cancels old batch/status polling before the new token is used.
      if (changeKey && !onKeyChange(key, session)) return
      if (result.data) setData(result.data)
      if (changeKey) { setKey(''); setChangeKey(false) }
      setPassword(''); setChangePassword(false)
      setNotice(result.data?.restartRequired ? '设置已持久保存。订阅与管理密钥已生效，其他修改请重启服务。' : '设置已持久保存并生效。')
    } catch (e) { setError(e instanceof ApiError ? e.message : '保存失败') }
    finally { setSaving(false) }
  }
  const s = data?.settings
  return <div className="space-y-5 animate-rise">
    {error && <p role="alert" className="glass rounded-[18px] p-4 text-[var(--color-negative)]">{error}</p>}
    {notice && <p role="status" className="glass rounded-[18px] p-4">{notice}</p>}
    <GlassCard className="p-5 space-y-3">
      <h2 className="text-[17px] font-semibold">服务设置</h2>
      <p className="text-[13px] text-[var(--color-muted)]">配置直接保存在数据库。订阅列表、周期和管理密钥实时生效；监听端口、API 开关、代理认证、连接池、超时、日志与测活参数需要重启。</p>
      <p role="status" className="text-[13px]">{data ? data.restartRequired ? '有已保存设置等待重启生效' : '当前运行设置已同步' : '正在加载…'}</p>
      <button onClick={() => void load()} disabled={saving} className="btn-ghost">重新加载</button>
    </GlassCard>
    {s && <>
      <GlassCard className="p-5 grid sm:grid-cols-2 gap-4">
        {([['proxyPort', '代理端口'], ['apiPort', '管理端口'], ['authUsername', '代理认证用户名'], ['checkURL', '测活 URL']] as const).map(([field, label]) => <label key={field} className="space-y-1 text-[13px]"><span>{label}</span><input aria-label={label} className="input-glass" value={s[field]} onChange={e => update(field, e.target.value)} />{field === 'authUsername' && <span className="block text-[12px] leading-relaxed text-[var(--color-muted)]">客户端用户名可追加 <code className="mono">-国家代码</code>，例如 <code className="mono">admin-us</code>，只使用已测得 US 出口的代理。直接使用原用户名仍轮询全池。</span>}</label>)}
        <label className="flex items-center gap-2 text-[13px]"><input type="checkbox" checked={s.apiEnabled} onChange={e => update('apiEnabled', e.target.checked)} />启用管理 API（修改后需重启）</label>
        <label className="flex items-center gap-2 text-[13px]"><input type="checkbox" checked={s.accessLog} onChange={e => update('accessLog', e.target.checked)} />访问日志</label>
        {([['maxIdleConns', '总空闲连接上限'], ['maxIdleConnsPerHost', '每主机空闲连接上限'], ['maxRetryCount', '转发重试次数'], ['requestTimeoutSeconds', '请求超时（秒）'], ['checkRetry', '测活重试次数'], ['proxyURLIntervalSeconds', '订阅刷新周期（秒，0 为一次）']] as const).map(([field, label]) => <label key={field} className="space-y-1 text-[13px]">{label}<input aria-label={label} type="number" className="input-glass" value={s[field]} onChange={e => update(field, Number(e.target.value))} /></label>)}
      </GlassCard>
      <GlassCard className="p-5 space-y-3">
        <label className="block text-[13px]">启用的远程订阅（每行一个；清空即停用）<textarea aria-label="远程订阅" className="input-glass mono mt-2" rows={4} value={urls} onChange={e => setUrls(e.target.value)} /></label>
        <p className="text-[12px] text-[var(--color-muted)]">停用会保留来源历史。离线重启恢复数据库快照，有损旧失效别名命中需先完成显式完整 URL 映射。</p>
      </GlassCard>
      <GlassCard className="p-5 space-y-3">
        <p className="text-[13px]">管理密钥已设置；代理密码{data.authPasswordSet ? '已设置' : '为空'}。读取设置不会回传密码或管理密钥。</p>
        <label className="flex items-center gap-2 text-[13px]"><input type="checkbox" checked={changeKey} onChange={e => setChangeKey(e.target.checked)} />更换管理密钥（提交成功后当前页面自动使用新密钥）</label>
        {changeKey && <input aria-label="新管理密钥" type="password" autoComplete="new-password" className="input-glass" value={key} onChange={e => setKey(e.target.value)} />}
        <label className="flex items-center gap-2 text-[13px]"><input type="checkbox" checked={changePassword} onChange={e => setChangePassword(e.target.checked)} />更换代理密码（留空表示清除，需重启）</label>
        {changePassword && <input aria-label="新代理密码" type="password" autoComplete="new-password" className="input-glass" value={password} onChange={e => setPassword(e.target.value)} />}
        <button onClick={() => void save()} disabled={saving || (changeKey && !key.trim())} className="btn-primary">{saving ? '保存中…' : '保存设置'}</button>
      </GlassCard>
    </>}
  </div>
}
