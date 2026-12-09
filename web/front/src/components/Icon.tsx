interface IconProps {
  name: 'share' | 'download' | 'check' | 'safari' | 'chevron'
  size?: number
}

export function Icon({ name, size = 19 }: IconProps) {
  const common = {
    width: size,
    height: size,
    viewBox: '0 0 24 24',
    fill: 'none',
    stroke: 'currentColor',
    strokeWidth: 1.8,
    strokeLinecap: 'round' as const,
    strokeLinejoin: 'round' as const,
    'aria-hidden': true,
  }

  switch (name) {
    case 'share':
      return (
        <svg {...common}>
          <path d="M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8" />
          <polyline points="16 6 12 2 8 6" />
          <line x1="12" y1="2" x2="12" y2="15" />
        </svg>
      )
    case 'download':
      return (
        <svg {...common}>
          <path d="M12 3v12" />
          <polyline points="7 10 12 15 17 10" />
          <path d="M4 19h16" />
        </svg>
      )
    case 'check':
      return (
        <svg {...common} strokeWidth={2.4}>
          <polyline points="20 6 9 17 4 12" />
        </svg>
      )
    case 'safari':
      return (
        <svg {...common} strokeWidth={2.2}>
          <line x1="7" y1="17" x2="17" y2="7" />
          <polyline points="7 7 17 7 17 17" />
        </svg>
      )
    case 'chevron':
      return (
        <svg {...common}>
          <polyline points="9 18 15 12 9 6" />
        </svg>
      )
  }
}
