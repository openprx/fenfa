type Name = 'share' | 'download' | 'check' | 'safari' | 'chevron'

const PATHS: Record<Name, { d: string; sw?: number }> = {
  share: { d: 'M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8M16 6l-4-4-4 4M12 2v13' },
  download: { d: 'M12 3v12M7 10l5 5 5-5M4 19h16' },
  check: { d: 'M20 6L9 17l-5-5', sw: 2.4 },
  safari: { d: 'M7 17L17 7M7 7h10v10', sw: 2.2 },
  chevron: { d: 'M9 18l6-6-6-6' },
}

export function Icon({ name, size = 19 }: { name: Name; size?: number }) {
  const { d, sw = 1.8 } = PATHS[name]
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={sw} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d={d} />
    </svg>
  )
}
