import { useCallback, useEffect, useState } from 'react'
import { fetchUdidStatus, readNonceCookie } from '../lib/api'
import type { UdidStatus } from '../types'

const PROFILE_FLAG_TTL = 15 * 60 * 1000
const PROFILE_KEY = 'fenfa_device_profile_started'

export function markProfileStarted(): void {
  try {
    sessionStorage.setItem(PROFILE_KEY, String(Date.now()))
  } catch {
    // storage may be unavailable in private mode
  }
}

export function profileStartedRecently(): boolean {
  try {
    const raw = sessionStorage.getItem(PROFILE_KEY)
    if (!raw) return false
    return Date.now() - Number(raw) < PROFILE_FLAG_TTL
  } catch {
    return false
  }
}

function cleanRegistrationRedirect(): void {
  const url = new URL(window.location.href)
  if (url.searchParams.get('udid_bound') !== '1') return
  url.searchParams.delete('udid_bound')
  url.searchParams.delete('variant')
  const next = `${url.pathname}${url.search}${url.hash}`
  window.history.replaceState(null, '', next)
}

export interface UdidState {
  bound: boolean
  eligibility: UdidStatus['eligibility']
  checking: boolean
}

export function useUdidStatus(variantID: string, releaseID: string) {
  const [state, setState] = useState<UdidState>({ bound: false, eligibility: 'unknown', checking: true })

  const refresh = useCallback(async () => {
    if (!variantID) return
    setState((current) => ({ ...current, checking: true }))
    try {
      const status = await fetchUdidStatus(variantID, releaseID, readNonceCookie())
      if (status.bound) {
        try {
          sessionStorage.removeItem(PROFILE_KEY)
        } catch {
          // storage may be unavailable in private mode
        }
      }
      setState({
        bound: status.bound,
        eligibility: status.eligibility,
        checking: false,
      })
    } catch {
      setState((current) => ({ ...current, checking: false }))
    }
  }, [variantID, releaseID])

  useEffect(() => {
    if (variantID) cleanRegistrationRedirect()
    void refresh()
  }, [refresh, variantID])

  return { ...state, refresh }
}
