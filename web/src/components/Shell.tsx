import { NavLink, Outlet, useLocation } from 'react-router-dom'

interface ShellProps {
  onLogout: () => void
  token: string
}

const NAV_ITEMS = [
  { to: '/settings', label: '设置', icon: <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" className="w-[18px] h-[18px]"><path d="M4 6h16M4 12h16M4 18h16"/><circle cx="8" cy="6" r="2"/><circle cx="16" cy="12" r="2"/><circle cx="10" cy="18" r="2"/></svg> },
  {
    to: '/',
    label: '概览',
    icon: (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" className="w-[18px] h-[18px]">
        <rect x="3" y="3" width="7" height="7" rx="2" />
        <rect x="14" y="3" width="7" height="7" rx="2" />
        <rect x="3" y="14" width="7" height="7" rx="2" />
        <rect x="14" y="14" width="7" height="7" rx="2" />
      </svg>
    ),
  },
  {
    to: '/proxies',
    label: '代理管理',
    icon: (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" className="w-[18px] h-[18px]">
        <circle cx="6" cy="6" r="2.5" />
        <circle cx="18" cy="6" r="2.5" />
        <circle cx="12" cy="18" r="2.5" />
        <path d="M8 7.5l2.5 8M16 7.5l-2.5 8M8.5 6h7" />
      </svg>
    ),
  },
  {
    to: '/regions',
    label: '区域筛选',
    icon: (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" className="w-[18px] h-[18px]">
        <circle cx="12" cy="12" r="9" />
        <path d="M3 12h18M12 3c2.8 2.6 4.2 5.6 4.2 9s-1.4 6.4-4.2 9c-2.8-2.6-4.2-5.6-4.2-9s1.4-6.4 4.2-9z" />
      </svg>
    ),
  },
  {
    to: '/extract',
    label: 'API 提取',
    icon: (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" className="w-[18px] h-[18px]">
        <path d="m7 7-5 5 5 5m10-10 5 5-5 5M14 4l-4 16" />
      </svg>
    ),
  },
  {
    to: '/transfer',
    label: '导入导出',
    icon: (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" className="w-[18px] h-[18px]">
        <path d="M12 3v12M7.5 10.5L12 15l4.5-4.5" />
        <path d="M4 17v2a2 2 0 002 2h12a2 2 0 002-2v-2" />
      </svg>
    ),
  },
]

const PAGE_TITLES: Record<string, { title: string; subtitle: string }> = {
  '/settings': { title: '设置', subtitle: '数据库配置与生效状态' },
  '/': { title: '概览', subtitle: '代理池运行状态一览' },
  '/proxies': { title: '代理管理', subtitle: '测活、单个测试与代理列表' },
  '/regions': { title: '区域筛选', subtitle: '按出口国家或地区筛选代理' },
  '/extract': { title: 'API 提取', subtitle: '生成提取链接，按轮询顺序获取上游代理地址' },
  '/transfer': { title: '导入导出', subtitle: '批量导入代理或导出当前列表' },
}

export default function Shell({ onLogout, token }: ShellProps) {
  const location = useLocation()
  const meta = PAGE_TITLES[location.pathname] || PAGE_TITLES['/']

  return (
    <div className="min-h-screen flex">
      {/* 侧边栏 */}
      <aside className="hidden md:flex w-[248px] shrink-0 flex-col p-5 gap-8 sticky top-0 h-screen">
        <div className="flex items-center gap-3 px-2 pt-2">
          <div className="w-9 h-9 rounded-[12px] flex items-center justify-center bg-gradient-to-b from-[#ff9a4d] to-[#ff6a00] shadow-[0_6px_16px_-6px_rgba(255,106,0,0.65)]">
            <svg viewBox="0 0 24 24" fill="none" stroke="white" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className="w-5 h-5">
              <path d="M4 12h16M12 4v16" />
              <circle cx="12" cy="12" r="3" fill="white" stroke="none" />
            </svg>
          </div>
          <div className="leading-tight">
            <div className="text-[15px] font-semibold tracking-tight">ProxyFlow</div>
            <div className="text-[11px] text-[var(--color-faint)]">代理池控制台</div>
          </div>
        </div>

        <nav className="glass rounded-[22px] p-2 flex flex-col gap-1">
          {NAV_ITEMS.map((item) => (
            <NavLink
              key={item.to}
              to={item.to}
              end={item.to === '/'}
              className={({ isActive }) =>
                `flex items-center gap-3 px-3.5 py-2.5 rounded-[16px] text-[13.5px] font-medium transition-all duration-200 ${
                  isActive
                    ? 'bg-white/85 text-[var(--color-accent-deep)] shadow-[0_4px_14px_-6px_rgba(31,31,35,0.25)]'
                    : 'text-[var(--color-muted)] hover:bg-white/50 hover:text-[var(--color-ink)]'
                }`
              }
            >
              {item.icon}
              {item.label}
            </NavLink>
          ))}
        </nav>

        <div className="mt-auto glass rounded-[20px] p-4 space-y-3">
          <div className="flex items-center gap-2">
            <span className="w-2 h-2 rounded-full bg-[var(--color-positive)] shadow-[0_0_0_3px_rgba(52,168,83,0.16)]" />
            <span className="text-[12px] font-medium text-[var(--color-muted)]">服务在线</span>
          </div>
          <div className="text-[11px] text-[var(--color-faint)] break-all">
            {window.location.host}
          </div>
          {token && (
            <button
              onClick={onLogout}
              className="text-[12px] font-medium text-[var(--color-muted)] hover:text-[var(--color-ink)] transition-colors cursor-pointer"
            >
              退出管理登录
            </button>
          )}
        </div>
      </aside>

      {/* 主内容区 */}
      <div className="flex-1 min-w-0 px-5 sm:px-8 lg:px-12 py-6 lg:py-10 max-w-[1280px]">
        <header className="flex flex-wrap items-end justify-between gap-4 mb-8">
          <div>
            <h1 className="text-[28px] lg:text-[32px] font-semibold tracking-[-0.03em] leading-tight">
              {meta.title}
            </h1>
            <p className="text-[13.5px] text-[var(--color-muted)] mt-1.5">{meta.subtitle}</p>
          </div>
          {/* 移动端导航 */}
          <nav className="md:hidden flex gap-1 glass rounded-full p-1">
            {NAV_ITEMS.map((item) => (
              <NavLink
                key={item.to}
                to={item.to}
                end={item.to === '/'}
                title={item.label}
                aria-label={item.label}
                className={({ isActive }) =>
                  `p-2 rounded-full transition-colors ${
                    isActive
                      ? 'bg-white text-[var(--color-accent-deep)]'
                      : 'text-[var(--color-muted)]'
                  }`
                }
              >
                {item.icon}
              </NavLink>
            ))}
          </nav>
          {token && <button onClick={onLogout} className="md:hidden! btn-ghost !py-1.5 !text-[12px]">退出登录</button>}
        </header>

        <Outlet />
      </div>
    </div>
  )
}
