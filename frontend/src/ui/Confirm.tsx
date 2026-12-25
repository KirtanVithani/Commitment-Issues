import { useEffect, useRef, type ReactNode } from 'react'

interface Props {
  open: boolean
  title: string
  action: string
  children: ReactNode
  onConfirm: () => void
  onClose: () => void
}

export function Confirm({ open, title, action, children, onConfirm, onClose }: Props) {
  const dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    if (open) dialog.current?.showModal()
    else dialog.current?.close()
  }, [open])
  return (
    <dialog ref={dialog} className="dialog confirm" onClose={onClose} aria-labelledby="confirm-title">
      <h2 id="confirm-title">{title}</h2>
      <p>{children}</p>
      <footer>
        <button type="button" onClick={onClose}>Cancel</button>
        <button type="button" className="primary" onClick={onConfirm}>{action}</button>
      </footer>
    </dialog>
  )
}
