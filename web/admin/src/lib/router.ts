import { useEffect, useState } from 'react'

export type Route = { name: 'products' } | { name: 'product'; id: string } | { name: 'devices' } | { name: 'records' } | { name: 'settings' } | { name: 'signing' } | { name: 'tokens' }

const parseHash = () => window.location.hash.replace(/^#/, '') || '/products'

export function parseRoute(hash: string): Route {
  const parts = hash.split('?')[0].split('/').filter(Boolean)
  if (parts[0] === 'products' && parts[1]) return { name: 'product', id: decodeURIComponent(parts[1]) }
  if (parts[0] === 'devices' || parts[0] === 'records' || parts[0] === 'settings' || parts[0] === 'signing' || parts[0] === 'tokens') return { name: parts[0] }
  return { name: 'products' }
}

export const navigate = (path: string) => { window.location.hash = path }

export function useHashRoute(): string {
  const [hash, setHash] = useState(parseHash)
  useEffect(() => {
    const onHash = () => setHash(parseHash())
    window.addEventListener('hashchange', onHash)
    if (!window.location.hash) window.history.replaceState(null, '', '#/products')
    return () => window.removeEventListener('hashchange', onHash)
  }, [])
  return hash
}
