import type { MapFile, MapNode, MergeMap } from '../api'

export const STRAND = 24
export const LANE_HEAD = 46
export const ROW = 132
/** Space between a lane's cell and the card drawn in it. */
export const CARD_INSET = 10
const CARD_FOOT = 14
const LANE_GAP = 16
const MARGIN = 44
const TAIL = 64
const MIN_LANE = 380
/** Shelved lanes snap to this many columns so their edges line up. */
const GRID = 12
/** Node sizes, shared by drawing, call arrows and the moving layer. */
export const RADIUS = { conflict: 18, resolved: 15, overlap: 12, group: 13, ours: 8, theirs: 8 }
const STEP = { conflict: 156, resolved: 156, overlap: 138, ours: 112, theirs: 112, group: 96 }
/** Longer runs of one-sided changes fold into a single "+n" node so conflicts stay in view. */
const FOLD_OVER = 4

export interface Item {
  id: string
  type: MapNode['type'] | 'group'
  x: number
  /** Width available to the label. */
  room: number
  node?: MapNode
  /** Set on groups. */
  count?: number
  ours?: number
  theirs?: number
}

export interface Row {
  y: number
  items: Item[]
  first: boolean
  last: boolean
}

export interface Lane {
  index: number
  file: MapFile
  x: number
  y: number
  width: number
  height: number
  rows: Row[]
}

export interface Layout {
  lanes: Lane[]
  width: number
  height: number
  positions: Map<string, { x: number; y: number; radius: number }>
}

type Draft = Omit<Item, 'x' | 'room'>

export function groupId(file: MapFile, firstNode: MapNode): string {
  return `group:${file.path}:${firstNode.id}`
}

function fold(file: MapFile, expanded: ReadonlySet<string>): Draft[] {
  const items: Draft[] = []
  let run: MapNode[] = []
  const flush = () => {
    if (run.length > FOLD_OVER) {
      const id = groupId(file, run[0])
      if (!expanded.has(id)) {
        const ours = run.filter((n) => n.type === 'ours').length
        items.push({ id, type: 'group', count: run.length, ours, theirs: run.length - ours })
        run = []
        return
      }
    }
    for (const node of run) items.push({ id: node.id, type: node.type, node })
    run = []
  }
  for (const node of file.nodes) {
    if (node.type === 'ours' || node.type === 'theirs') run.push(node)
    else {
      flush()
      items.push({ id: node.id, type: node.type, node })
    }
  }
  flush()
  return items
}

export function layoutMap(map: MergeMap, width: number, expanded: ReadonlySet<string>): Layout {
  const lanes: Lane[] = []
  const positions: Layout['positions'] = new Map()
  const usable = Math.max(width, 420)
  // Short lanes share a shelf, side by side, so a wide screen shows more files at once.
  const shelf = { x: 0, y: 12, height: 0 }

  map.files.forEach((file, index) => {
    const items = fold(file, expanded)
    const natural = MARGIN + 34 + items.reduce((sum, item) => sum + STEP[item.type], 0) + TAIL
    const columns = Math.max(1, Math.floor(usable / Math.max(natural, titleWidth(file), MIN_LANE)))
    const laneWidth = columns === 1 ? usable : Math.ceil(Math.max(natural, titleWidth(file), MIN_LANE) / (usable / GRID)) * (usable / GRID)
    if (shelf.x + laneWidth > usable + 1) {
      fillShelf(lanes, usable)
      shelf.y += shelf.height + LANE_GAP
      shelf.x = 0
      shelf.height = 0
    }
    const y = shelf.y
    const lane: Lane = { index, file, x: shelf.x, y, width: laneWidth, height: 0, rows: [] }
    let row: Row = { y: y + LANE_HEAD + ROW / 2, items: [], first: true, last: false }
    let x = lane.x + MARGIN + 34
    for (const draft of items) {
      const step = STEP[draft.type]
      if (row.items.length > 0 && x + step > lane.x + laneWidth - TAIL + 1) {
        lane.rows.push(row)
        row = { y: row.y + ROW, items: [], first: false, last: false }
        x = lane.x + MARGIN - 8
      }
      const item: Item = { ...draft, x: x + step / 2, room: step - 10 }
      row.items.push(item)
      positions.set(item.id, { x: item.x, y: row.y + height(item.type), radius: RADIUS[item.type] })
      x += step
    }
    row.last = true
    lane.rows.push(row)
    lane.height = LANE_HEAD + lane.rows.length * ROW + CARD_FOOT
    lanes.push(lane)
    shelf.x += laneWidth
    shelf.height = Math.max(shelf.height, lane.height)
  })
  fillShelf(lanes, usable)
  return { lanes, width: usable, height: shelf.y + shelf.height + LANE_GAP, positions }
}

/** The last card on a shelf takes the space that is left, so the right edges line up. */
function fillShelf(lanes: Lane[], usable: number): void {
  const last = lanes.at(-1)
  if (last) last.width = usable - last.x
}

/** How far a node sits from the centre line of its row. */
export function height(type: Item['type']): number {
  return type === 'ours' ? -STRAND : type === 'theirs' ? STRAND : 0
}

const titleWidth = (file: MapFile) => 64 + file.path.length * 8 + 120

/** Where a strand passes a node: 0 is the centre line, -1 our side, 1 their side. */
export function bend(type: Item['type'], side: -1 | 1): number {
  if (type === 'conflict' || type === 'resolved') return 0
  if (type === 'overlap') return side * 0.42
  return side
}

export function visibleLanes(layout: Layout, top: number, bottom: number): Lane[] {
  const { lanes } = layout
  let low = 0
  let high = lanes.length
  while (low < high) {
    const middle = (low + high) >> 1
    if (lanes[middle].y + lanes[middle].height < top) low = middle + 1
    else high = middle
  }
  let end = low
  while (end < lanes.length && lanes[end].y <= bottom) end++
  return lanes.slice(low, end)
}

export function hitTest(layout: Layout, x: number, y: number): Item | null {
  for (const lane of visibleLanes(layout, y, y)) {
    for (const row of lane.rows) {
      if (Math.abs(y - row.y) > ROW / 2) continue
      for (const item of row.items) {
        const cy = row.y + height(item.type)
        if (Math.abs(x - item.x) < Math.min(item.room / 2, 44) && Math.abs(y - cy) < 34) return item
      }
    }
  }
  return null
}

/** Conflicts still to settle, in the order they appear. */
export function openConflicts(map: MergeMap): { file: MapFile; node: MapNode }[] {
  return map.files.flatMap((file) => file.nodes.filter((n) => n.type === 'conflict').map((node) => ({ file, node })))
}
