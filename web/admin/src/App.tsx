import { useCallback, useEffect, useMemo, useState } from 'react'
import { FeedbackProvider } from './components/Feedback'
import { AUTH_ERROR_EVENT, clearToken, getToken, listProducts } from './lib/api'
import { joinClasses } from './lib/format'
import { parseRoute, useHashRoute } from './lib/router'
import { DeviceSettingsPage } from './pages/DeviceSettingsPage'
import { LibraryPage } from './pages/LibraryPage'
import { LoginPage } from './pages/LoginPage'
import { WorkbenchPage } from './pages/WorkbenchPage'
import type { ProductSummary } from './types'

export function App() {
  const hash = useHashRoute()
  const route = parseRoute(hash)
  const [authed, setAuthed] = useState(() => Boolean(getToken()))
  const [notice, setNotice] = useState('')
  const [products, setProducts] = useState<ProductSummary[]>([])
  const [loadingProducts, setLoadingProducts] = useState(false)

  const reloadProducts = useCallback(async () => {
    if (!getToken()) return
    setLoadingProducts(true)
    try {
      setProducts(await listProducts())
    } finally {
      setLoadingProducts(false)
    }
  }, [])

  useEffect(() => {
    if (!authed) return
    void reloadProducts().catch(() => undefined)
  }, [authed, reloadProducts])

  useEffect(() => {
    const onAuthError = () => {
      clearToken()
      setAuthed(false)
      setProducts([])
      setNotice('登录已失效，请重新输入管理员 Token。')
    }
    window.addEventListener(AUTH_ERROR_EVENT, onAuthError)
    return () => window.removeEventListener(AUTH_ERROR_EVENT, onAuthError)
  }, [])

  useEffect(() => {
    document.title = 'Fenfa 管理后台'
  }, [])

  const currentProduct = useMemo(() => {
    if (route.name === 'product') return products.find((product) => product.id === route.id) || null
    return null
  }, [route, products])

  const installHref = useMemo(() => {
    const target = currentProduct || products.find((product) => product.published) || products[0]
    return target ? `${window.location.origin}/products/${target.slug}` : ''
  }, [currentProduct, products])

  if (!authed) {
    return (
      <FeedbackProvider>
        <LoginPage
          onLogin={() => {
            setNotice('')
            setAuthed(true)
          }}
          notice={notice}
        />
      </FeedbackProvider>
    )
  }

  const productsActive = route.name === 'products' || route.name === 'product'
  const devicesActive = route.name === 'devices' || route.name === 'records' || route.name === 'settings'

  return (
    <FeedbackProvider>
      <div className="admin-shell">
        <header className="admin-top">
          <a className="admin-wordmark" href="#/products">
            Fenfa
          </a>
          <nav className="admin-nav" aria-label="后台导航">
            <a className={joinClasses('admin-nav-link', productsActive && 'admin-nav-link--on')} href="#/products">
              产品
            </a>
            <a className={joinClasses('admin-nav-link', devicesActive && 'admin-nav-link--on')} href="#/devices">
              设备与设置
            </a>
          </nav>
          {installHref ? (
            <a className="admin-open" href={installHref} target="_blank" rel="noreferrer">
              打开安装页 ↗
            </a>
          ) : (
            <span className="admin-open admin-open--muted">打开安装页 ↗</span>
          )}
        </header>

        <main className="admin-main">
          {route.name === 'product' ? (
            <WorkbenchPage productID={route.id} onChanged={() => void reloadProducts().catch(() => undefined)} />
          ) : route.name === 'devices' || route.name === 'records' || route.name === 'settings' ? (
            <DeviceSettingsPage view={route.name} />
          ) : (
            <LibraryPage products={products} loading={loadingProducts} reload={reloadProducts} />
          )}
        </main>
      </div>
    </FeedbackProvider>
  )
}
