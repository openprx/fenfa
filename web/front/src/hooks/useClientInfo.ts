import { useEffect, useState } from 'react'
import { detectClient, refineClientArch, type ClientInfo } from '../lib/platform'

export function useClientInfo(): ClientInfo {
  const [client, setClient] = useState<ClientInfo>(() => detectClient())

  useEffect(() => {
    let cancelled = false
    refineClientArch(detectClient()).then((next) => {
      if (!cancelled) setClient(next)
    })
    return () => {
      cancelled = true
    }
  }, [])

  return client
}
