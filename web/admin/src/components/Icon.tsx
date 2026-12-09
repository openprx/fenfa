type Name = 'copy' | 'external' | 'plus' | 'trash' | 'edit' | 'back' | 'check' | 'upload' | 'download' | 'eye' | 'eye-off'

const PATHS: Record<Name, { d: string; sw?: number }> = {
  copy: { d: 'M11 9h7a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2h-7a2 2 0 0 1-2-2v-7a2 2 0 0 1 2-2ZM5 15V5a2 2 0 0 1 2-2h10' },
  external: { d: 'M7 17L17 7M7 7h10v10' },
  plus: { d: 'M12 5v14M5 12h14' },
  trash: { d: 'M4 7h16M9 7V5a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2M6 7l1 13h10l1-13' },
  edit: { d: 'M12 20h9M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z' },
  back: { d: 'M19 12H5M12 19l-7-7 7-7' },
  check: { d: 'M20 6L9 17l-5-5', sw: 2.2 },
  upload: { d: 'M12 16V4M7 9l5-5 5 5M4 20h16' },
  download: { d: 'M12 4v12M7 11l5 5 5-5M4 20h16' },
  eye: { d: 'M2.5 12s3.5-6 9.5-6 9.5 6 9.5 6-3.5 6-9.5 6S2.5 12 2.5 12ZM12 9.5a2.5 2.5 0 1 0 0 5 2.5 2.5 0 0 0 0-5Z' },
  'eye-off': { d: 'm3 3 18 18M10.6 5.2A10.9 10.9 0 0 1 12 5c6 0 9.5 7 9.5 7a17.4 17.4 0 0 1-3.2 4M6.1 6.6C3.8 8.4 2.5 12 2.5 12s3.5 7 9.5 7c1.4 0 2.7-.4 3.9-1M9.9 9.9a3 3 0 0 0 4.2 4.2' },
}

export function Icon({ name, size = 16 }: { name: Name; size?: number }) {
  const { d, sw = 1.8 } = PATHS[name]
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={sw} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d={d} />
    </svg>
  )
}
