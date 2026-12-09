import type { ProductInfo } from '../types'

interface AppIconProps {
  product: ProductInfo
  className?: string
  faded?: boolean
  done?: boolean
}

export function AppIcon({ product, className = 'app-icon', faded = false, done = false }: AppIconProps) {
  return (
    <div className={`${className}${done ? ' app-icon--done' : ''}${faded ? ' app-icon--faded' : ''}`}>
      {product.icon_url ? (
        <img src={product.icon_url} alt={product.name} />
      ) : (
        <span className="app-icon-glyph">{product.name.slice(0, 1).toUpperCase()}</span>
      )}
    </div>
  )
}
