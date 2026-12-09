import { useEffect, useState } from 'react'

export type Route =
  | { name: 'products' }
  | { name: 'product'; id: string }
  | { name: 'devices' }
  | { name: 'records' }
  | { name: 'settings' }

function parseHash(): string {
  const raw = window.location.hash.replace(/^#/, '')
  if (!raw || raw === '/') return '/products'
  return raw
}

export function parseRoute(hash: string): Route {
  const clean = hash.split('?')[0]
  const parts = clean.split('/').filter(Boolean)
  if (parts[0] === 'products' && parts[1]) return { name: 'product', id: decodeURIComponent(parts[1]) }
  if (parts[0] === 'devices') return { name: 'devices' }
  if (parts[0] === 'records') return { name: 'records' }
  if (parts[0] === 'settings') return { name: 'settings' }
  return { name: 'products' }
}

export function navigate(path: string): void {
  window.location.hash = path
}

export function useHashRoute(): string {
  const [hash, setHash] = useState(parseHash)

  useEffect(() => {
    const listener = () => setHash(parseHash())
    window.addEventListener('hashchange', listener)
    if (!window.location.hash) window.history.replaceState(null, '', '#/products')
    return () => window.removeEventListener('hashchange', listener)
  }, [])

  return hash
}
