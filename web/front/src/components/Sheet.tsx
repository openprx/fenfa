import { useEffect, useId, type ReactNode } from 'react'

export function Sheet({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  const titleID = useId()
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') onClose() }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [onClose])

  return (
    <div className="sheet-mask" onClick={onClose}>
      <section className="sheet" role="dialog" aria-modal="true" aria-labelledby={titleID} onClick={(e) => e.stopPropagation()}>
        <div className="sheet-grab" aria-hidden="true" />
        <div className="sheet-head">
          <h2 className="sheet-title" id={titleID}>{title}</h2>
          <button type="button" className="sheet-done" onClick={onClose}>完成</button>
        </div>
        {children}
      </section>
    </div>
  )
}
