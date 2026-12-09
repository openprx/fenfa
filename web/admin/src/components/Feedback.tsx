import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { joinClasses } from '../lib/format'

interface ConfirmOptions {
  title: string
  message: string
  confirmText?: string
  cancelText?: string
  danger?: boolean
}

interface FeedbackValue {
  notify: (message: string, tone?: 'default' | 'success' | 'danger') => void
  confirm: (options: ConfirmOptions) => Promise<boolean>
}

const FeedbackContext = createContext<FeedbackValue | null>(null)

export function useFeedback(): FeedbackValue {
  const value = useContext(FeedbackContext)
  if (!value) throw new Error('FeedbackProvider missing')
  return value
}

interface ToastState {
  message: string
  tone: 'default' | 'success' | 'danger'
}

export function FeedbackProvider({ children }: { children: ReactNode }) {
  const [toast, setToast] = useState<ToastState | null>(null)
  const [confirmOptions, setConfirmOptions] = useState<ConfirmOptions | null>(null)
  const resolverRef = useRef<((value: boolean) => void) | null>(null)
  const toastTimer = useRef<number | null>(null)

  const notify = useCallback((message: string, tone: 'default' | 'success' | 'danger' = 'default') => {
    if (toastTimer.current) window.clearTimeout(toastTimer.current)
    setToast({ message, tone })
    toastTimer.current = window.setTimeout(() => setToast(null), 2800)
  }, [])

  const confirm = useCallback((options: ConfirmOptions) => {
    setConfirmOptions(options)
    return new Promise<boolean>((resolve) => {
      resolverRef.current = resolve
    })
  }, [])

  const finish = useCallback((value: boolean) => {
    resolverRef.current?.(value)
    resolverRef.current = null
    setConfirmOptions(null)
  }, [])

  useEffect(() => {
    return () => {
      if (toastTimer.current) window.clearTimeout(toastTimer.current)
    }
  }, [])

  return (
    <FeedbackContext.Provider value={{ notify, confirm }}>
      {children}
      {toast ? (
        <div className={joinClasses('toast', toast.tone === 'success' && 'toast--success', toast.tone === 'danger' && 'toast--danger')} role="status">
          {toast.message}
        </div>
      ) : null}
      {confirmOptions ? (
        <div className="modal-mask" onClick={() => finish(false)}>
          <div className="modal modal--confirm" role="dialog" aria-modal="true" onClick={(event) => event.stopPropagation()}>
            <h2 className="modal-title">{confirmOptions.title}</h2>
            <p className="modal-text">{confirmOptions.message}</p>
            <div className="modal-actions">
              <button type="button" className="btn btn--soft" onClick={() => finish(false)}>
                {confirmOptions.cancelText || '取消'}
              </button>
              <button
                type="button"
                className={joinClasses('btn', confirmOptions.danger ? 'btn--danger' : 'btn--primary')}
                onClick={() => finish(true)}
              >
                {confirmOptions.confirmText || '确认'}
              </button>
            </div>
          </div>
        </div>
      ) : null}
    </FeedbackContext.Provider>
  )
}

interface ModalProps {
  title: string
  onClose: () => void
  children: ReactNode
  size?: 'normal' | 'wide'
}

export function Modal({ title, onClose, children, size = 'normal' }: ModalProps) {
  const titleID = useId()

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') onClose()
    }
    document.addEventListener('keydown', onKeyDown)
    return () => document.removeEventListener('keydown', onKeyDown)
  }, [onClose])

  return (
    <div className="modal-mask" onClick={onClose}>
      <section
        className={joinClasses('modal', size === 'wide' && 'modal--wide')}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleID}
        onClick={(event) => event.stopPropagation()}
      >
        <h2 className="modal-title" id={titleID}>
          {title}
        </h2>
        {children}
      </section>
    </div>
  )
}
