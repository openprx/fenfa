import { createContext, useCallback, useContext, useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { joinClasses } from '../lib/format'

interface ConfirmOptions { title: string; message: string; confirmText?: string; cancelText?: string; danger?: boolean }
type Tone = 'default' | 'success' | 'danger'
interface FeedbackValue { notify: (message: string, tone?: Tone) => void; confirm: (options: ConfirmOptions) => Promise<boolean> }

const FeedbackContext = createContext<FeedbackValue | null>(null)
export function useFeedback(): FeedbackValue {
  const v = useContext(FeedbackContext)
  if (!v) throw new Error('FeedbackProvider missing')
  return v
}

export function FeedbackProvider({ children }: { children: ReactNode }) {
  const [toast, setToast] = useState<{ message: string; tone: Tone } | null>(null)
  const [confirmOpt, setConfirmOpt] = useState<ConfirmOptions | null>(null)
  const resolverRef = useRef<((v: boolean) => void) | null>(null)
  const timerRef = useRef<number | null>(null)

  const notify = useCallback((message: string, tone: Tone = 'default') => {
    if (timerRef.current) window.clearTimeout(timerRef.current)
    setToast({ message, tone })
    timerRef.current = window.setTimeout(() => setToast(null), 2800)
  }, [])
  const confirm = useCallback((options: ConfirmOptions) => {
    setConfirmOpt(options)
    return new Promise<boolean>((resolve) => { resolverRef.current = resolve })
  }, [])
  const finish = useCallback((v: boolean) => { resolverRef.current?.(v); resolverRef.current = null; setConfirmOpt(null) }, [])
  useEffect(() => () => { if (timerRef.current) window.clearTimeout(timerRef.current) }, [])

  return (
    <FeedbackContext.Provider value={{ notify, confirm }}>
      {children}
      {toast ? <div className={joinClasses('toast', toast.tone !== 'default' && `toast--${toast.tone}`)} role="status">{toast.message}</div> : null}
      {confirmOpt ? (
        <div className="modal-mask" onClick={() => finish(false)}>
          <div className="modal modal--confirm" role="dialog" aria-modal="true" onClick={(e) => e.stopPropagation()}>
            <h2 className="modal-title">{confirmOpt.title}</h2>
            <p className="modal-text">{confirmOpt.message}</p>
            <div className="modal-actions">
              <button type="button" className="btn btn--soft" onClick={() => finish(false)}>{confirmOpt.cancelText || '取消'}</button>
              <button type="button" className={joinClasses('btn', confirmOpt.danger ? 'btn--danger' : 'btn--primary')} onClick={() => finish(true)}>
                {confirmOpt.confirmText || '确认'}
              </button>
            </div>
          </div>
        </div>
      ) : null}
    </FeedbackContext.Provider>
  )
}

export function Modal({ title, onClose, children, size = 'normal' }: {
  title: string; onClose: () => void; children: ReactNode; size?: 'normal' | 'wide'
}) {
  const titleID = useId()
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') onClose() }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [onClose])
  return (
    <div className="modal-mask" onClick={onClose}>
      <section className={joinClasses('modal', size === 'wide' && 'modal--wide')} role="dialog" aria-modal="true" aria-labelledby={titleID} onClick={(e) => e.stopPropagation()}>
        <h2 className="modal-title" id={titleID}>{title}</h2>
        {children}
      </section>
    </div>
  )
}

export function Field({ label, className, children }: { label: string; className?: string; children: ReactNode }) {
  return <label className={joinClasses('field', className)}><span>{label}</span>{children}</label>
}
