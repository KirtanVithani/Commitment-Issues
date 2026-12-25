import { bend, CARD_INSET, height as offsetOf, LANE_HEAD, RADIUS, ROW, STRAND, visibleLanes, type Item, type Lane, type Layout, type Row } from './layout'

export interface Palette {
  paper: string
  card: string
  sunk: string
  light: string
  ink: string
  soft: string
  faint: string
  strong: string
  ours: string
  theirs: string
  conflict: string
  conflictText: string
  conflictWash: string
  settled: string
  settledText: string
  settledWash: string
}

export interface Camera {
  x: number
  y: number
  scale: number
}

/** One-off animations by node: a fresh settle, and the ease in and out of hover and selection. */
export interface Effects {
  /** Milliseconds since the map first appeared. */
  age: number
  untying: ReadonlyMap<string, number>
  emphasis: ReadonlyMap<string, number>
  /** How far a lane still is from its new place after the layout changed. */
  shift: (lane: Lane) => { x: number; y: number }
}

export interface Scene {
  layout: Layout
  camera: Camera
  width: number
  height: number
  palette: Palette
  selected: string | null
  hovered: string | null
  drafts: ReadonlySet<string>
  neighbours: Map<string, { to: string[]; from: string[] }>
  effects: Effects
}

const FONT = '"Schibsted Grotesk Variable", system-ui, sans-serif'
const LABEL_SCALE = 0.55
const KIND_SCALE = 0.8
const REVEAL = 650
const STAGGER = 55
/** The moving layer is skipped when zoomed out this far, where it could not be seen. */
const FLOW_SCALE = 0.35
const PULSE = 46
const PULSE_GAP = 300

const clamp = (value: number) => Math.max(0, Math.min(1, value))
const ease = (t: number) => 1 - (1 - t) ** 3

export function readPalette(element: Element): Palette {
  const css = getComputedStyle(element)
  const value = (name: string) => css.getPropertyValue(name).trim()
  return {
    paper: value('--paper'),
    card: value('--raised'),
    sunk: value('--sunk'),
    light: value('--light'),
    ink: value('--ink'),
    soft: value('--ink-soft'),
    faint: value('--line'),
    strong: value('--line-strong'),
    ours: value('--ours'),
    theirs: value('--theirs'),
    conflict: value('--conflict'),
    conflictText: value('--conflict-text'),
    conflictWash: value('--conflict-wash'),
    settled: value('--settled'),
    settledText: value('--settled-text'),
    settledWash: value('--settled-wash'),
  }
}

/** How long the opening animation lasts with the lanes now on screen. */
export const revealTime = (scene: Pick<Scene, 'layout' | 'camera' | 'height'>) => REVEAL + STAGGER * sceneLanes(scene).length

function sceneLanes(scene: Pick<Scene, 'layout' | 'camera' | 'height'>): Lane[] {
  const top = scene.camera.y / scene.camera.scale
  return visibleLanes(scene.layout, top, top + scene.height / scene.camera.scale)
}

function place(ctx: CanvasRenderingContext2D, { camera }: Scene, dpr: number): void {
  ctx.setTransform(dpr * camera.scale, 0, 0, dpr * camera.scale, -camera.x * dpr, -camera.y * dpr)
}

export function drawMap(ctx: CanvasRenderingContext2D, scene: Scene, dpr: number): void {
  const { width, height, palette, effects } = scene
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
  ctx.fillStyle = palette.paper
  ctx.fillRect(0, 0, width, height)
  place(ctx, scene, dpr)

  sceneLanes(scene).forEach((lane, i) => {
    const reveal = ease(clamp((effects.age - i * STAGGER) / REVEAL))
    if (reveal === 0) return
    const shift = effects.shift(lane)
    ctx.save()
    ctx.translate(shift.x, shift.y + (1 - reveal) * 16)
    ctx.globalAlpha = reveal
    drawCard(ctx, scene, lane)
    if (lane.file.kind === 'done') ctx.globalAlpha *= 0.6
    drawTitle(ctx, scene, lane)
    if (reveal < 1) {
      ctx.beginPath()
      ctx.rect(lane.x, lane.y, lane.width * reveal, lane.height)
      ctx.clip()
    }
    for (const row of lane.rows) {
      drawStrands(ctx, scene, lane, row)
      for (const item of row.items) drawItem(ctx, scene, row, item)
    }
    ctx.restore()
  })
  ctx.globalAlpha = 1
}

/** The moving layer: light running along the strands, and a slow pulse around open conflicts.
 *  Without a time only the call arrows are drawn. */
export function drawFlow(ctx: CanvasRenderingContext2D, scene: Scene, now: number | null, dpr: number): void {
  const { palette, camera } = scene
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
  ctx.clearRect(0, 0, scene.width, scene.height)
  place(ctx, scene, dpr)
  if (now !== null && camera.scale >= FLOW_SCALE) {
    for (const lane of sceneLanes(scene)) {
      if (lane.file.kind === 'done') continue
      for (const row of lane.rows) {
        ctx.lineCap = 'round'
        ctx.lineWidth = 3
        ctx.setLineDash([PULSE, PULSE_GAP])
        ctx.strokeStyle = palette.light
        ctx.globalAlpha = 0.6
        for (const side of [1, -1] as const) {
          ctx.lineDashOffset = -now * 0.075 + (side === 1 ? (PULSE + PULSE_GAP) / 2 : 0)
          traceStrand(ctx, lane, row, side)
          ctx.stroke()
        }
        ctx.setLineDash([])
        ctx.globalAlpha = 1
        ctx.globalCompositeOperation = 'destination-out'
        if (row.first) dot(ctx, lane.x + 34, row.y, 7, '#000')
        if (row.last && isJoined(lane)) dot(ctx, strandEnd(lane, row), row.y, 8, '#000')
        for (const item of row.items) dot(ctx, item.x, row.y + offsetOf(item.type), RADIUS[item.type] + 3, '#000')
        ctx.globalCompositeOperation = 'source-over'
        for (const item of row.items) {
          if (item.type !== 'conflict') continue
          const beat = (now / 2600 + item.x / 900) % 1
          ctx.beginPath()
          ctx.arc(item.x, row.y, 21 + 15 * ease(beat), 0, Math.PI * 2)
          ctx.strokeStyle = palette.conflict
          ctx.globalAlpha = 0.45 * (1 - beat)
          ctx.lineWidth = 2
          ctx.stroke()
          ctx.globalAlpha = 1
        }
      }
    }
  }
  drawCalls(ctx, scene, now ?? 0)
}

function drawCard(ctx: CanvasRenderingContext2D, { palette, camera }: Scene, lane: Lane): void {
  ctx.beginPath()
  ctx.roundRect(lane.x + CARD_INSET, lane.y, lane.width - 2 * CARD_INSET, lane.height, 12)
  ctx.fillStyle = palette.card
  ctx.fill()
  ctx.strokeStyle = palette.faint
  ctx.lineWidth = 1 / Math.min(1, camera.scale)
  ctx.stroke()
}

function drawTitle(ctx: CanvasRenderingContext2D, scene: Scene, lane: Lane): void {
  const { palette, camera } = scene
  const { file } = lane
  const size = Math.min(15 / Math.min(camera.scale, 1), LANE_HEAD * 0.8)
  const y = lane.y + 29
  const slash = file.path.lastIndexOf('/') + 1
  ctx.textAlign = 'left'
  ctx.textBaseline = 'alphabetic'
  ctx.font = `650 ${size}px ${FONT}`
  ctx.fillStyle = palette.ink
  const name = file.path.slice(slash)
  ctx.fillText(name, lane.x + 26, y)
  let x = lane.x + 26 + ctx.measureText(name).width + size * 0.7
  ctx.font = `420 ${size * 0.88}px ${FONT}`
  if (slash > 0) {
    ctx.fillStyle = palette.soft
    const folder = file.path.slice(0, slash - 1)
    ctx.fillText(folder, x, y)
    x += ctx.measureText(folder).width + size
  }
  const [text, colour, wash] = status(lane, palette)
  ctx.font = `600 ${size * 0.84}px ${FONT}`
  const wide = ctx.measureText(text).width
  ctx.beginPath()
  ctx.roundRect(x, y - size * 1.05, wide + size * 1.2, size * 1.5, size * 0.4)
  ctx.fillStyle = wash
  ctx.fill()
  ctx.fillStyle = colour
  ctx.fillText(text, x + size * 0.6, y)
}

function status({ file }: Lane, palette: Palette): [text: string, colour: string, wash: string] {
  const open = (text: string): [string, string, string] => [text, palette.conflictText, palette.conflictWash]
  const calm = (text: string): [string, string, string] => [text, palette.settledText, palette.settledWash]
  if (file.kind === 'done') return calm('Marked as resolved')
  if (file.kind === 'clean') return calm('Merges cleanly')
  if (file.kind === 'will_conflict') return open('Will conflict')
  if (file.conflicts > 0) return open(`${file.conflicts} ${file.conflicts === 1 ? 'conflict' : 'conflicts'}`)
  return calm('Every conflict settled')
}

const isJoined = ({ file }: Lane) => file.conflicts === 0 && file.kind !== 'will_conflict'

function strandEnd(lane: Lane, row: Row): number {
  if (!row.last) return lane.x + lane.width - CARD_INSET - 10
  const last = row.items.at(-1)
  return (last ? last.x + last.room / 2 : lane.x + 80) + 40
}

/** Builds the path of one side through a row and returns where it stops. */
function traceStrand(ctx: CanvasRenderingContext2D, lane: Lane, row: Row, side: 1 | -1): { x: number; y: number } {
  const endX = strandEnd(lane, row)
  let x = lane.x + (row.first ? 34 : CARD_INSET + 10)
  let y = row.first ? row.y : row.y + side * STRAND
  ctx.beginPath()
  ctx.moveTo(x, y)
  const curve = (nextX: number, nextY: number) => {
    const middle = (x + nextX) / 2
    ctx.bezierCurveTo(middle, y, middle, nextY, nextX, nextY)
    x = nextX
    y = nextY
  }
  // Between two points on the centre line the strands bow apart, so both stay visible.
  const to = (nextX: number, nextY: number) => {
    if (y === row.y && nextY === row.y) curve((x + nextX) / 2, row.y + side * STRAND * 0.75)
    curve(nextX, nextY)
  }
  for (const item of row.items) to(item.x, row.y + bend(item.type, side) * STRAND)
  if (row.last && isJoined(lane)) to(endX, row.y)
  else to(row.last ? endX - 22 : endX, row.y + side * STRAND)
  return { x, y }
}

function drawStrands(ctx: CanvasRenderingContext2D, scene: Scene, lane: Lane, row: Row): void {
  const { palette, camera } = scene
  const joined = isJoined(lane)
  ctx.lineWidth = Math.max(3, 1.6 / camera.scale)
  ctx.lineCap = 'round'
  for (const side of [1, -1] as const) {
    ctx.strokeStyle = side === -1 ? palette.ours : palette.theirs
    const { x, y } = traceStrand(ctx, lane, row, side)
    ctx.stroke()
    if (row.last && !joined) {
      ctx.setLineDash([2, 8])
      ctx.beginPath()
      ctx.moveTo(x + 8, y)
      ctx.lineTo(x + 30, y + side * 7)
      ctx.stroke()
      ctx.setLineDash([])
    }
  }
  if (row.first) dot(ctx, lane.x + 34, row.y, 6, palette.ink)
  if (row.last && joined) dot(ctx, strandEnd(lane, row), row.y, 7, palette.settled)
}

function dot(ctx: CanvasRenderingContext2D, x: number, y: number, radius: number, fill: string): void {
  ctx.beginPath()
  ctx.arc(x, y, radius, 0, Math.PI * 2)
  ctx.fillStyle = fill
  ctx.fill()
}

function drawItem(ctx: CanvasRenderingContext2D, scene: Scene, row: Row, item: Item): void {
  const { palette, camera } = scene
  const emphasis = scene.effects.emphasis.get(item.id) ?? 0
  const active = item.id === scene.selected
  const x = item.x
  const y = row.y + offsetOf(item.type)

  if (emphasis > 0) {
    ctx.save()
    ctx.globalAlpha *= emphasis
    ctx.beginPath()
    ctx.arc(x, y, RADIUS[item.type] + 5 + 5 * emphasis, 0, Math.PI * 2)
    if (active) {
      ctx.strokeStyle = palette.ink
      ctx.lineWidth = 2.5
      ctx.stroke()
    } else {
      ctx.fillStyle = palette.sunk
      ctx.fill()
    }
    ctx.restore()
    ctx.save()
    ctx.translate(x, y)
    ctx.scale(1 + 0.1 * emphasis, 1 + 0.1 * emphasis)
    ctx.translate(-x, -y)
  }
  drawNode(ctx, scene, item, x, y)
  if (emphasis > 0) ctx.restore()
  if (camera.scale >= LABEL_SCALE) drawLabel(ctx, scene, row, item, active)
}

function drawNode(ctx: CanvasRenderingContext2D, scene: Scene, item: Item, x: number, y: number): void {
  const { palette } = scene
  switch (item.type) {
    case 'conflict':
      ring(ctx, palette, x, y, 18, palette.ours, palette.theirs)
      dot(ctx, x, y, 12.5, palette.conflict)
      ctx.strokeStyle = palette.card
      ctx.lineWidth = 2
      for (const side of [-1, 1]) {
        ctx.beginPath()
        ctx.moveTo(x - 6, y + side * 4)
        ctx.bezierCurveTo(x - 1, y + side * 4, x + 1, y - side * 4, x + 6, y - side * 4)
        ctx.stroke()
      }
      if (scene.drafts.has(item.id)) {
        dot(ctx, x + 16, y - 16, 9, palette.card)
        dot(ctx, x + 16, y - 16, 7, palette.ink)
        sparkle(ctx, x + 16, y - 16, 4.5, palette.card)
      }
      break
    case 'resolved': {
      const source = item.node?.source
      const upper = source === 'theirs' ? palette.theirs : source === 'ours' || source === 'both' ? palette.ours : palette.settled
      const lower = source === 'ours' ? palette.ours : source === 'theirs' || source === 'both' ? palette.theirs : palette.settled
      const progress = scene.effects.untying.get(item.id) ?? 1
      if (progress < 1) {
        ctx.save()
        ctx.globalAlpha *= 1 - progress
        ctx.strokeStyle = palette.settled
        ctx.lineWidth = 3
        for (const lag of [0, 0.22]) {
          const t = clamp((progress - lag) / (1 - lag))
          ctx.beginPath()
          ctx.arc(x, y, 18 + 38 * ease(t), 0, Math.PI * 2)
          ctx.stroke()
        }
        ctx.restore()
      }
      ring(ctx, palette, x, y, 15, upper, lower)
      dot(ctx, x, y, 10 * overshoot(clamp(progress * 1.8)), palette.settled)
      ctx.strokeStyle = palette.card
      ctx.lineWidth = 2
      ctx.setLineDash([14])
      ctx.lineDashOffset = 14 * (1 - clamp(progress * 2.4 - 1))
      ctx.beginPath()
      ctx.moveTo(x - 4.5, y + 0.5)
      ctx.lineTo(x - 1, y + 4)
      ctx.lineTo(x + 5, y - 3.5)
      if (progress > 0.42) ctx.stroke()
      ctx.setLineDash([])
      break
    }
    case 'overlap':
      ring(ctx, palette, x, y, 12, palette.ours, palette.theirs)
      break
    case 'group':
      for (const side of [-1, 1]) {
        const count = side === -1 ? item.ours : item.theirs
        if (!count) continue
        const colour = side === -1 ? palette.ours : palette.theirs
        const cy = y + side * STRAND
        for (const shift of [-7, 0, 7]) dot(ctx, x + shift, cy, 5.5, palette.card)
        for (const shift of [-7, 0, 7]) dot(ctx, x + shift, cy, 4, colour)
      }
      break
    default: {
      const colour = item.type === 'ours' ? palette.ours : palette.theirs
      dot(ctx, x, y, 9, palette.card)
      if (item.node?.change === 'deleted') {
        ctx.beginPath()
        ctx.arc(x, y, 5.5, 0, Math.PI * 2)
        ctx.strokeStyle = colour
        ctx.lineWidth = 2.5
        ctx.stroke()
      } else dot(ctx, x, y, 7, colour)
    }
  }
}

const overshoot = (t: number) => t && 1 + 2.2 * (t - 1) ** 3 + 1.2 * (t - 1) ** 2

function sparkle(ctx: CanvasRenderingContext2D, x: number, y: number, r: number, fill: string): void {
  ctx.beginPath()
  ctx.moveTo(x, y - r)
  for (const [px, py] of [[r, 0], [0, r], [-r, 0], [0, -r]]) ctx.quadraticCurveTo(x, y, x + px, y + py)
  ctx.fillStyle = fill
  ctx.fill()
}

/** Two half rings, one per side, so a node shows whose code it holds. */
function ring(ctx: CanvasRenderingContext2D, palette: Palette, x: number, y: number, radius: number, upper: string, lower: string): void {
  dot(ctx, x, y, radius + 3, palette.card)
  ctx.lineWidth = 4
  ctx.lineCap = 'butt'
  for (const [start, colour] of [[Math.PI, upper], [0, lower]] as const) {
    ctx.beginPath()
    ctx.arc(x, y, radius, start, start + Math.PI)
    ctx.strokeStyle = colour
    ctx.stroke()
  }
  ctx.lineCap = 'round'
}

function drawLabel(ctx: CanvasRenderingContext2D, scene: Scene, row: Row, item: Item, active: boolean): void {
  const { palette } = scene
  const strong = item.type === 'conflict' || item.type === 'resolved'
  ctx.textAlign = 'center'
  ctx.textBaseline = 'alphabetic'
  const name = item.type === 'group' ? `${item.count} more changes` : (item.node?.name ?? '')
  const y = item.type === 'ours' ? row.y - STRAND - 16 : row.y + STRAND + (strong ? 24 : 26)
  ctx.font = `${strong || active ? 640 : 460} 13.5px ${FONT}`
  ctx.fillStyle = strong || active ? palette.ink : palette.soft
  ctx.fillText(fit(ctx, name, item.room), item.x, y)
  if (item.type === 'conflict' && scene.camera.scale >= KIND_SCALE && item.node) {
    ctx.font = `440 12px ${FONT}`
    ctx.fillStyle = palette.soft
    ctx.fillText(fit(ctx, `${item.node.kind}, line ${item.node.line}`, item.room), item.x, y + 16)
  }
}

const fitted = new Map<string, string>()

function fit(ctx: CanvasRenderingContext2D, text: string, room: number): string {
  const key = `${ctx.font}|${room}|${text}`
  const cached = fitted.get(key)
  if (cached !== undefined) return cached
  let result = text
  if (ctx.measureText(text).width > room) {
    let low = 1
    let high = text.length
    while (low < high) {
      const middle = (low + high + 1) >> 1
      if (ctx.measureText(text.slice(0, middle) + '…').width <= room) low = middle
      else high = middle - 1
    }
    result = text.slice(0, low) + '…'
  }
  if (fitted.size > 5000) fitted.clear()
  fitted.set(key, result)
  return result
}

function drawCalls(ctx: CanvasRenderingContext2D, scene: Scene, now: number): void {
  const id = scene.hovered ?? scene.selected
  const links = id ? scene.neighbours.get(id) : undefined
  if (!id || !links) return
  for (const target of links.to) drawCall(ctx, scene, id, target, now)
  for (const source of links.from) drawCall(ctx, scene, source, id, now)
}

function drawCall(ctx: CanvasRenderingContext2D, scene: Scene, fromId: string, toId: string, now: number): void {
  const from = scene.layout.positions.get(fromId)
  const to = scene.layout.positions.get(toId)
  if (!from || !to) return
  const sameRow = Math.abs(from.y - to.y) <= 2 * STRAND
  const lift = sameRow ? Math.min(ROW * 0.55, 24 + Math.abs(to.x - from.x) * 0.16) : 0
  const start = { x: from.x, y: from.y + (sameRow ? -1 : Math.sign(to.y - from.y)) * (from.radius + 5) }
  const end = { x: to.x, y: to.y + (sameRow ? -1 : Math.sign(from.y - to.y)) * (to.radius + 7) }
  const control = sameRow
    ? { x: (start.x + end.x) / 2, y: start.y - lift }
    : { x: (start.x + end.x) / 2 + (start.x === end.x ? 60 : 0), y: (start.y + end.y) / 2 }
  ctx.strokeStyle = scene.palette.ink
  ctx.fillStyle = scene.palette.ink
  ctx.globalAlpha = 0.75
  ctx.lineWidth = 1.75
  ctx.setLineDash([6, 5])
  ctx.lineDashOffset = -now * 0.03
  ctx.beginPath()
  ctx.moveTo(start.x, start.y)
  ctx.quadraticCurveTo(control.x, control.y, end.x, end.y)
  ctx.stroke()
  ctx.setLineDash([])
  const angle = Math.atan2(end.y - control.y, end.x - control.x)
  ctx.beginPath()
  ctx.moveTo(end.x, end.y)
  ctx.lineTo(end.x - 9 * Math.cos(angle - 0.45), end.y - 9 * Math.sin(angle - 0.45))
  ctx.lineTo(end.x - 9 * Math.cos(angle + 0.45), end.y - 9 * Math.sin(angle + 0.45))
  ctx.fill()
  ctx.globalAlpha = 1
}
