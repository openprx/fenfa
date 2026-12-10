import { useCallback, useEffect, useMemo, useState } from 'react'
import { FeedbackProvider } from './components/Feedback'
import { AUTH_ERROR_EVENT, clearToken, getToken, listProducts, whoAmI } from './lib/api'
import { joinClasses } from './lib/format'
import { parseRoute, useHashRoute } from './lib/router'
import { DeviceSettingsPage, type DeviceSettingsView } from './pages/DeviceSettingsPage'
import { LibraryPage } from './pages/LibraryPage'
import { LoginPage } from './pages/LoginPage'
import { TokensPage } from './pages/TokensPage'
import { WorkbenchPage } from './pages/WorkbenchPage'
import type { ProductSummary } from './types'

export function App() {
  const route = parseRoute(useHashRoute())
  const [authed, setAuthed] = useState(() => Boolean(getToken()))
  const [notice, setNotice] = useState('')
  const [products, setProducts] = useState<ProductSummary[]>([])
  const [loading, setLoading] = useState(false)
  // Personal tokens only manage their products; device, settings, and token pages need an admin token.
  const [isAdmin, setIsAdmin] = useState(false)
  const [who, setWho] = useState('')

  const reload = useCallback(async () => {
    if (!getToken()) return
    setLoading(true)
    try { setProducts(await listProducts()) } finally { setLoading(false) }
  }, [])

  useEffect(() => { if (authed) void reload().catch(() => undefined) }, [authed, reload])
  useEffect(() => {
    if (!authed) return
    whoAmI().then((w) => { setIsAdmin(w.scope === 'admin'); setWho(w.scope === 'admin' ? '管理员' : `个人 Token · ${w.name || ''}`) })
      .catch(() => { setIsAdmin(false); setWho('') })
  }, [authed])
  const logout = useCallback((notice: string) => { clearToken(); setAuthed(false); setProducts([]); setIsAdmin(false); setWho(''); setNotice(notice) }, [])
  useEffect(() => {
    const onErr = () => logout('登录已失效，请重新输入 Token。')
    window.addEventListener(AUTH_ERROR_EVENT, onErr)
    return () => window.removeEventListener(AUTH_ERROR_EVENT, onErr)
  }, [logout])
  useEffect(() => { document.title = 'Fenfa 管理后台' }, [])

  const installHref = useMemo(() => {
    const cur = route.name === 'product' ? products.find((p) => p.id === route.id) : null
    const target = cur || products.find((p) => p.published) || products[0]
    return target ? `${window.location.origin}/products/${target.slug}` : ''
  }, [route, products])

  if (!authed) {
    return (
      <FeedbackProvider>
        <LoginPage onLogin={() => { setNotice(''); setAuthed(true) }} notice={notice} />
      </FeedbackProvider>
    )
  }

  const productsActive = route.name === 'products' || route.name === 'product'
  const devicesActive = isAdmin && (route.name === 'devices' || route.name === 'records' || route.name === 'settings' || route.name === 'signing')
  const tokensActive = isAdmin && route.name === 'tokens'

  return (
    <FeedbackProvider>
      <div className="admin-shell">
        <header className="admin-top">
          <a className="admin-wordmark" href="#/products">Fenfa</a>
          <nav className="admin-nav" aria-label="后台导航">
            <a className={joinClasses('admin-nav-link', productsActive && 'admin-nav-link--on')} href="#/products">产品</a>
            {isAdmin ? <a className={joinClasses('admin-nav-link', devicesActive && 'admin-nav-link--on')} href="#/devices">设备与设置</a> : null}
            {isAdmin ? <a className={joinClasses('admin-nav-link', tokensActive && 'admin-nav-link--on')} href="#/tokens">Token</a> : null}
          </nav>
          {installHref ? (
            <a className="admin-open" href={installHref} target="_blank" rel="noreferrer">打开安装页 ↗</a>
          ) : <span className="admin-open admin-open--muted">打开安装页 ↗</span>}
          <div className="admin-user">
            {who ? <span className="admin-who">{who}</span> : null}
            <button type="button" className="text-btn" onClick={() => logout('')}>退出登录</button>
          </div>
        </header>
        <main className="admin-main">
          {route.name === 'product' ? (
            <WorkbenchPage productID={route.id} isAdmin={isAdmin} onChanged={() => void reload().catch(() => undefined)} />
          ) : tokensActive ? (
            <TokensPage products={products} />
          ) : devicesActive ? (
            <DeviceSettingsPage view={route.name as DeviceSettingsView} />
          ) : (
            <LibraryPage products={products} loading={loading} reload={reload} />
          )}
        </main>
      </div>
    </FeedbackProvider>
  )
}
