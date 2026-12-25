import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { MergeMap } from '../api'
import { Icon } from '../ui/icons'
import { drawFlow, drawMap, readPalette, revealTime, type Camera, type Palette, type Scene } from './draw'
import { hitTest, layoutMap, type Lane, type Layout } from './layout'

interface Props {
  map: MergeMap
  selected: string | null
  drafts: ReadonlySet<string>
  theme: string
  motion: boolean
  onSelect: (id: string | null) => void
}

const MIN_SCALE = 0.12
const MAX_SCALE = 1.8
const STRIP = 14
const NO_DRAFTS: ReadonlySet<string> = new Set()

/** The moving layer runs at half the screen's rate, which is plenty for slow light. */
const FLOW_FRAME = 32
const GLIDE = 380
const SHIFT = 420
const HOVER = 140

const clamp = (value: number, low: number, high: number) => Math.max(low, Math.min(high, value))
const ease = (t: number) => 1 - (1 - t) ** 3

export function MapCanvas({ map, selected, drafts = NO_DRAFTS, theme, motion, onSelect }: Props) {
  const frame = useRef<HTMLDivElement>(null)
  const canvas = useRef<HTMLCanvasElement>(null)
  const flow = useRef<HTMLCanvasElement>(null)
  const strip = useRef<HTMLCanvasElement>(null)
  const [size, setSize] = useState({ width: 0, height: 0 })
  const [expanded, setExpanded] = useState<ReadonlySet<string>>(new Set())
  const [zoom, setZoom] = useState(1)
  /** Above 1 the lanes flow across a wider sheet, which is how the overview fits a large merge. */
  const [spread, setSpread] = useState(1)

  const camera = useRef<Camera>({ x: 0, y: 0, scale: 1 })
  const hovered = useRef<string | null>(null)
  const moving = useRef(motion)
  const palette = useRef<Palette | null>(null)
  const pending = useRef(0)
  const revealStart = useRef<number | null>(null)
  const lastPaint = useRef(0)
  const emphasis = useRef(new Map<string, number>())
  const drawn = useRef<{ layout: Layout; places: Map<string, { x: number; y: number }> } | null>(null)
  const shifted = useRef<{ from: Map<string, { x: number; y: number }>; start: number } | null>(null)
  const scene = useRef<Scene | null>(null)
  const untying = useRef(new Map<string, number>())
  const known = useRef<Set<string> | null>(null)
  const glide = useRef<{ from: Camera; to: Camera; start: number } | null>(null)

  const layout = useMemo<Layout>(() => layoutMap(map, (size.width - STRIP) * spread, expanded), [map, size.width, spread, expanded])
  const neighbours = useMemo(() => {
    const all = new Map<string, { to: string[]; from: string[] }>()
    const entry = (id: string) => {
      let found = all.get(id)
      if (!found) all.set(id, (found = { to: [], from: [] }))
      return found
    }
    for (const link of map.links) {
      entry(link.from).to.push(link.to)
      entry(link.to).from.push(link.from)
    }
    return all
  }, [map])

  const paint = useRef<(now: number) => void>(() => {})
  /** False while lanes are still arriving or gliding, when the light would not line up with them. */
  const settledIn = useRef(false)
  const paintFlow = useRef((now: number) => {
    const context = flow.current?.getContext('2d')
    if (!context || !scene.current) return
    if (settledIn.current) drawFlow(context, scene.current, moving.current ? now : null, window.devicePixelRatio || 1)
    else context.clearRect(0, 0, context.canvas.width, context.canvas.height)
  })
  const redraw = useCallback(() => {
    if (!pending.current) pending.current = requestAnimationFrame((now) => paint.current(now))
  }, [])

  const limit = useCallback(
    (next: Camera): Camera => ({
      scale: next.scale,
      x: clamp(next.x, 0, Math.max(0, layout.width * next.scale - size.width + STRIP)),
      y: clamp(next.y, 0, Math.max(0, layout.height * next.scale - size.height)),
    }),
    [layout, size],
  )

  useEffect(() => {
    paint.current = (now) => {
      pending.current = 0
      const context = canvas.current?.getContext('2d')
      if (!context || !frame.current || size.width === 0) return
      palette.current ??= readPalette(frame.current)
      let animating = false

      if (glide.current) {
        const { from, to, start } = glide.current
        const t = clamp((now - start) / GLIDE, 0, 1)
        const k = ease(t)
        camera.current = {
          x: from.x + (to.x - from.x) * k,
          y: from.y + (to.y - from.y) * k,
          scale: from.scale + (to.scale - from.scale) * k,
        }
        if (t < 1) animating = true
        else glide.current = null
      }
      let age = Infinity
      if (map.files.length > 0) {
        if (!moving.current) revealStart.current = -Infinity
        revealStart.current ??= now
        age = now - revealStart.current
      }
      const revealing = age < revealTime({ layout, camera: camera.current, height: size.height })
      if (revealing) animating = true
      const elapsed = Math.min(64, now - lastPaint.current)
      lastPaint.current = now
      const wanted = new Set([selected, hovered.current].filter((id) => id !== null))
      for (const id of wanted) if (!emphasis.current.has(id)) emphasis.current.set(id, 0)
      for (const [id, value] of emphasis.current) {
        const target = wanted.has(id) ? 1 : 0
        const step = moving.current ? elapsed / HOVER : 1
        const next = clamp(value + Math.sign(target - value) * step, 0, 1)
        if (next === 0 && target === 0) emphasis.current.delete(id)
        else emphasis.current.set(id, next)
        if (next !== target) animating = true
      }

      // Lanes that move when the layout changes glide from their old place.
      if (drawn.current?.layout !== layout) {
        if (drawn.current && moving.current) shifted.current = { from: drawn.current.places, start: now }
        drawn.current = { layout, places: new Map(layout.lanes.map((lane) => [lane.file.repo + lane.file.path, lane])) }
      }
      const left = shifted.current ? 1 - ease(clamp((now - shifted.current.start) / SHIFT, 0, 1)) : 0
      if (left > 0) animating = true
      else shifted.current = null
      const shift = (lane: Lane) => {
        const from = shifted.current?.from.get(lane.file.repo + lane.file.path)
        // A lane from far away would only streak past, so it starts at most one screen off.
        return from ? { x: (from.x - lane.x) * left, y: clamp(from.y - lane.y, -size.height, size.height) * left } : { x: 0, y: 0 }
      }
      const progress = new Map<string, number>()
      for (const [id, start] of untying.current) {
        const t = (now - start) / 650
        if (t >= 1) untying.current.delete(id)
        else {
          progress.set(id, Math.max(0, t))
          animating = true
        }
      }
      const dpr = window.devicePixelRatio || 1
      scene.current = {
        layout, camera: camera.current, ...size, palette: palette.current,
        selected, hovered: hovered.current, drafts, neighbours,
        effects: { age, untying: progress, emphasis: emphasis.current, shift },
      }
      drawMap(context, scene.current, dpr)
      settledIn.current = left === 0 && !revealing
      paintFlow.current(now)
      drawStrip(strip.current, layout, camera.current, size.height, palette.current, dpr)
      if (animating) redraw()
    }
    redraw()
  }, [layout, size, selected, drafts, neighbours, map, redraw])

  useEffect(() => {
    moving.current = motion
    redraw()
    if (!motion) return
    let frame = 0
    let last = 0
    const tick = (now: number) => {
      frame = requestAnimationFrame(tick)
      if (now - last < FLOW_FRAME || pending.current) return
      last = now
      paintFlow.current(now)
    }
    frame = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(frame)
  }, [motion, redraw])

  useEffect(() => {
    palette.current = null
    redraw()
  }, [theme, redraw])

  useEffect(() => {
    void document.fonts?.ready.then(redraw)
    return () => cancelAnimationFrame(pending.current)
  }, [redraw])

  useEffect(() => {
    const element = frame.current!
    const observer = new ResizeObserver(([entry]) => {
      const width = Math.floor(entry.contentRect.width)
      const height = Math.floor(entry.contentRect.height)
      const dpr = window.devicePixelRatio || 1
      canvas.current!.width = width * dpr
      canvas.current!.height = height * dpr
      flow.current!.width = width * dpr
      flow.current!.height = height * dpr
      strip.current!.width = STRIP * dpr
      strip.current!.height = height * dpr
      setSize({ width, height })
    })
    observer.observe(element)
    return () => observer.disconnect()
  }, [])

  useEffect(() => {
    const settled = new Set(map.files.flatMap((f) => f.nodes.filter((n) => n.type === 'resolved').map((n) => n.id)))
    if (known.current && moving.current) {
      for (const id of settled) if (!known.current.has(id)) untying.current.set(id, performance.now())
    }
    known.current = settled
    camera.current = limit(camera.current)
    redraw()
  }, [map, limit, redraw])

  const moveTo = useCallback(
    (target: Camera) => {
      const to = limit(target)
      if (!moving.current) camera.current = to
      else glide.current = { from: camera.current, to, start: performance.now() }
      setZoom(to.scale)
      redraw()
    },
    [limit, redraw],
  )

  useEffect(() => {
    if (!selected || size.height === 0) return
    const at = layout.positions.get(selected)
    if (!at) return
    const { scale, y, x } = camera.current
    const screenY = at.y * scale - y
    const screenX = at.x * scale - x
    if (screenY < 90 || screenY > size.height - 90 || screenX < 40 || screenX > size.width - 60 || scale < 0.5) {
      const next = Math.max(scale, 0.8)
      moveTo({ scale: next, x: at.x * next - size.width / 2, y: at.y * next - size.height / 2 })
    }
  }, [selected, layout, size, moveTo])

  const zoomAt = useCallback(
    (factor: number, px: number, py: number, smooth = false) => {
      const { x, y, scale } = smooth ? (glide.current?.to ?? camera.current) : camera.current
      const next = clamp(scale * factor, MIN_SCALE, MAX_SCALE)
      const target = { scale: next, x: ((x + px) / scale) * next - px, y: ((y + py) / scale) * next - py }
      if (smooth) {
        moveTo(target)
        return
      }
      glide.current = null
      camera.current = limit(target)
      setZoom(next)
      redraw()
    },
    [limit, moveTo, redraw],
  )

  useEffect(() => {
    const element = canvas.current!
    const onWheel = (event: WheelEvent) => {
      event.preventDefault()
      if (event.ctrlKey || event.metaKey) {
        zoomAt(Math.exp(-event.deltaY * 0.006), event.offsetX, event.offsetY)
        return
      }
      glide.current = null
      const unit = event.deltaMode === 1 ? 18 : 1
      const { x, y, scale } = camera.current
      camera.current = limit({ scale, x: x + event.deltaX * unit, y: y + event.deltaY * unit })
      redraw()
    }
    element.addEventListener('wheel', onWheel, { passive: false })
    return () => element.removeEventListener('wheel', onWheel)
  }, [limit, redraw, zoomAt])

  const drag = useRef<{ x: number; y: number; camera: Camera; moved: boolean } | null>(null)
  const itemAt = (event: React.PointerEvent) => {
    const box = canvas.current!.getBoundingClientRect()
    const { x, y, scale } = camera.current
    return hitTest(layout, (event.clientX - box.left + x) / scale, (event.clientY - box.top + y) / scale)
  }

  const onPointerMove = (event: React.PointerEvent) => {
    if (drag.current) {
      const dx = event.clientX - drag.current.x
      const dy = event.clientY - drag.current.y
      if (Math.abs(dx) + Math.abs(dy) > 4) drag.current.moved = true
      if (drag.current.moved) {
        const from = drag.current.camera
        camera.current = limit({ ...from, x: from.x - dx, y: from.y - dy })
        redraw()
      }
      return
    }
    const id = itemAt(event)?.id ?? null
    if (id !== hovered.current) {
      hovered.current = id
      canvas.current!.style.cursor = id ? 'pointer' : 'grab'
      redraw()
    }
  }

  const onPointerUp = (event: React.PointerEvent) => {
    const wasDrag = drag.current?.moved
    drag.current = null
    if (wasDrag) return
    const item = itemAt(event)
    if (item?.type === 'group') setExpanded((current) => new Set(current).add(item.id))
    else onSelect(item?.id ?? null)
  }

  const show = (scale: number) => {
    glide.current = null
    camera.current = { x: 0, y: 0, scale }
    setSpread(1 / scale)
    setZoom(scale)
    redraw()
  }

  const fit = () => {
    let low = MIN_SCALE
    let high = 1
    for (let i = 0; i < 7; i++) {
      const scale = (low + high) / 2
      if (layoutMap(map, (size.width - STRIP) / scale, expanded).height * scale <= size.height) low = scale
      else high = scale
    }
    show(low)
  }

  return (
    <div className="map" ref={frame}>
      <canvas
        ref={canvas}
        className="map-canvas"
        role="img"
        aria-label={`Conflict map of ${map.files.length} files. The file list offers the same conflicts as buttons.`}
        onPointerDown={(event) => {
          event.currentTarget.setPointerCapture(event.pointerId)
          glide.current = null
          drag.current = { x: event.clientX, y: event.clientY, camera: camera.current, moved: false }
        }}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={() => (drag.current = null)}
        onPointerLeave={() => {
          hovered.current = null
          redraw()
        }}
      />
      <canvas ref={flow} className="map-flow" aria-hidden="true" />
      <canvas
        ref={strip}
        className="map-strip"
        aria-hidden="true"
        onPointerDown={(event) => {
          const share = (event.clientY - event.currentTarget.getBoundingClientRect().top) / size.height
          moveTo({ ...camera.current, y: share * layout.height * camera.current.scale - size.height / 2 })
        }}
      />
      <div className="map-zoom" role="group" aria-label="Zoom">
        <button type="button" onClick={() => zoomAt(1 / 1.25, size.width / 2, size.height / 2, true)} aria-label="Zoom out">−</button>
        <button type="button" onClick={() => show(1)} aria-label="Reset zoom">{Math.round(zoom * 100)}%</button>
        <button type="button" onClick={() => zoomAt(1.25, size.width / 2, size.height / 2, true)} aria-label="Zoom in">+</button>
        <button type="button" onClick={fit}><Icon name="fit" size={16} /> Fit all</button>
      </div>
    </div>
  )
}

/** The strip at the edge shows every conflict in the merge, however long the map is. */
function drawStrip(element: HTMLCanvasElement | null, layout: Layout, camera: Camera, height: number, palette: Palette, dpr: number) {
  const context = element?.getContext('2d')
  if (!context) return
  context.setTransform(dpr, 0, 0, dpr, 0, 0)
  context.clearRect(0, 0, STRIP, height)
  if (layout.height * camera.scale <= height) return
  const ratio = height / layout.height
  context.fillStyle = palette.strong
  context.globalAlpha = 0.45
  context.fillRect(0, camera.y / camera.scale * ratio, STRIP, Math.max(18, (height / camera.scale) * ratio))
  context.globalAlpha = 1
  let lastY = -10
  for (const lane of layout.lanes) {
    const y = (lane.y + lane.height / 2) * ratio
    const open = lane.file.conflicts > 0 || lane.file.kind === 'will_conflict'
    if (!open && y - lastY < 2) continue
    context.fillStyle = open ? palette.conflict : palette.settled
    context.fillRect(4, y - 1.5, STRIP - 8, 3)
    lastY = y
  }
}
