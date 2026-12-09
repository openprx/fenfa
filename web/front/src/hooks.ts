import { useCallback, useEffect, useState } from 'react'
import QRCode from 'qrcode'
import { fetchUdidStatus, readNonceCookie } from './lib/api'
import { detectClient, refineClientArch, type ClientInfo } from './lib/platform'
import type { UdidStatus } from './types'

const PROFILE_TTL = 15 * 60 * 1000
const PROFILE_KEY = 'fenfa_device_profile_started'

export function markProfileStarted() { try { sessionStorage.setItem(PROFILE_KEY, String(Date.now())) } catch {} }
export function profileStartedRecently(): boolean {
  try { const raw = sessionStorage.getItem(PROFILE_KEY); return Boolean(raw && Date.now() - Number(raw) < PROFILE_TTL) } catch { return false }
}

export function useClientInfo(): ClientInfo {
  const [client, setClient] = useState<ClientInfo>(() => detectClient())
  useEffect(() => {
    let off = false
    refineClientArch(detectClient()).then((n) => { if (!off) setClient(n) })
    return () => { off = true }
  }, [])
  return client
}

export function useMediaQuery(query: string): boolean {
  const [matches, setMatches] = useState(() => (typeof window !== 'undefined' ? window.matchMedia(query).matches : false))
  useEffect(() => {
    const m = window.matchMedia(query), onChange = (e: MediaQueryListEvent) => setMatches(e.matches)
    setMatches(m.matches); m.addEventListener('change', onChange)
    return () => m.removeEventListener('change', onChange)
  }, [query])
  return matches
}

export function useQrCode(value: string, size: number): string {
  const [dataUrl, setDataUrl] = useState('')
  useEffect(() => {
    let off = false
    if (!value) { setDataUrl(''); return }
    QRCode.toDataURL(value, { width: size, margin: 1, errorCorrectionLevel: 'M', color: { dark: '#111216', light: '#ffffff' } })
      .then((u) => { if (!off) setDataUrl(u) }).catch(() => { if (!off) setDataUrl('') })
    return () => { off = true }
  }, [value, size])
  return dataUrl
}

export function useUdidStatus(variantID: string, releaseID: string) {
  const [state, setState] = useState<{ bound: boolean; eligibility: UdidStatus['eligibility']; checking: boolean }>({ bound: false, eligibility: 'unknown', checking: true })
  const refresh = useCallback(async () => {
    if (!variantID) return
    setState((s) => ({ ...s, checking: true }))
    try {
      const st = await fetchUdidStatus(variantID, releaseID, readNonceCookie())
      if (st.bound) { try { sessionStorage.removeItem(PROFILE_KEY) } catch {} }
      setState({ bound: st.bound, eligibility: st.eligibility, checking: false })
    } catch { setState((s) => ({ ...s, checking: false })) }
  }, [variantID, releaseID])
  useEffect(() => {
    if (variantID) {
      const url = new URL(window.location.href)
      if (url.searchParams.get('udid_bound') === '1') {
        url.searchParams.delete('udid_bound'); url.searchParams.delete('variant')
        window.history.replaceState(null, '', `${url.pathname}${url.search}${url.hash}`)
      }
    }
    void refresh()
  }, [refresh, variantID])
  return { ...state, refresh }
}
