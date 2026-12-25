import { useEffect, useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from 'react'

const KEY = 'motion'

export const motionOn = () => document.documentElement.dataset.motion !== 'off'

export function initialMotion(): boolean {
  try {
    const saved = localStorage.getItem(KEY)
    if (saved) return saved === 'on'
  } catch {
    // Storage can be blocked; the system preference still applies.
  }
  return !window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

export function applyMotion(on: boolean) {
  document.documentElement.dataset.motion = on ? 'on' : 'off'
}

export function saveMotion(on: boolean) {
  applyMotion(on)
  try {
    localStorage.setItem(KEY, on ? 'on' : 'off')
  } catch {
    // Losing the preference is harmless.
  }
}

/** Keeps its child on screen long enough to animate out. Style the exit with `.presence[data-leaving]`. */
export function Presence({ children, ms = 200 }: { children: ReactNode; ms?: number }) {
  const [held, setHeld] = useState(children)
  if (children && children !== held) setHeld(children)
  const leaving = !children && Boolean(held)
  useEffect(() => {
    if (!leaving) return
    const timer = setTimeout(() => setHeld(null), motionOn() ? ms : 0)
    return () => clearTimeout(timer)
  }, [leaving, ms])
  return <div className="presence" data-leaving={leaving || undefined} inert={leaving}>{held}</div>
}

/** Counts from the previous value to the next one. */
export function Count({ value }: { value: number }) {
  const element = useRef<HTMLSpanElement>(null)
  const shown = useRef(value)
  useEffect(() => {
    const from = shown.current
    if (from === value) return
    let frame = 0
    const start = performance.now()
    const step = (now: number) => {
      const t = motionOn() ? Math.min(1, (now - start) / 500) : 1
      shown.current = Math.round(from + (value - from) * (1 - (1 - t) ** 3))
      if (element.current) element.current.textContent = shown.current.toLocaleString()
      if (t < 1) frame = requestAnimationFrame(step)
    }
    frame = requestAnimationFrame(step)
    return () => cancelAnimationFrame(frame)
  }, [value])
  // The text is written by hand after the first render, so React must not own it.
  const [first] = useState(() => value.toLocaleString())
  return <span className="number" ref={element}>{first}</span>
}

/** Measures the active child so a single highlight can slide between siblings. */
export function useSlider<T extends HTMLElement>(active: unknown, selector = '[aria-current="page"], :has(> :checked)'): RefObject<T | null> {
  const container = useRef<T>(null)
  useLayoutEffect(() => {
    const parent = container.current
    if (!parent) return
    const measure = () => {
      const child = parent.querySelector<HTMLElement>(selector)
      parent.toggleAttribute('data-slider', Boolean(child))
      if (!child) return
      parent.style.setProperty('--slide-x', `${child.offsetLeft}px`)
      parent.style.setProperty('--slide-y', `${child.offsetTop}px`)
      parent.style.setProperty('--slide-w', `${child.offsetWidth}px`)
      parent.style.setProperty('--slide-h', `${child.offsetHeight}px`)
    }
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(parent)
    return () => observer.disconnect()
  }, [active, selector])
  return container
}
