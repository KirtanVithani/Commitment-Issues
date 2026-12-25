import type { ReactNode } from 'react'

export function Logo({ busy }: { busy: boolean }) {
  return (
    <svg className="logo" viewBox="0 0 32 32" data-busy={busy || undefined} aria-hidden="true">
      <path className="strand strand-ours" pathLength={1} d="M2 8c8 0 9 16 28 16" />
      <path className="strand strand-theirs" pathLength={1} d="M2 24c8 0 9-16 28-16" />
      <circle className="logo-knot" cx="15" cy="16" r="4.6" />
    </svg>
  )
}

const OURS = 'M10 60C60 60 70 22 120 22S180 60 220 60 270 98 320 98 380 60 430 60'
const THEIRS = 'M10 60C60 60 70 98 120 98S180 60 220 60 270 22 320 22 380 60 430 60'

/** Two branches leaving a common base, meeting in a knot and joining again. */
export function StrandScene({ state, progress = 1 }: { state: 'loading' | 'calm'; progress?: number }) {
  return (
    <svg className={`scene scene-${state}`} viewBox="0 0 440 120" aria-hidden="true" style={{ '--progress': progress } as React.CSSProperties}>
      {[OURS, THEIRS].map((d, i) => (
        <g key={d} className={i === 0 ? 'strand-ours' : 'strand-theirs'}>
          <path className="scene-track" d={d} />
          <path className="scene-line" pathLength={1} d={d} />
          <path className="scene-flow" pathLength={1} d={d} />
        </g>
      ))}
      <circle className="scene-end" cx="10" cy="60" r="7" />
      <circle className="scene-end" cx="430" cy="60" r="7" />
      <circle className="scene-halo" cx="220" cy="60" r="17" />
      <circle className="scene-knot" cx="220" cy="60" r="15" />
      {state === 'calm' && <path className="scene-check" pathLength={1} d="m213 60.5 5 5 9.5-10.5" />}
    </svg>
  )
}

export function Empty({ state, progress, title, children }: { state: 'loading' | 'calm'; progress?: number; title: string; children: ReactNode }) {
  return (
    <div className="empty">
      <StrandScene state={state} progress={progress} />
      <h2>{title}</h2>
      <div className="empty-text">{children}</div>
    </div>
  )
}
