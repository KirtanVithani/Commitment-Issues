import { useEffect, useMemo, useRef, useState } from 'react'
import type { MapFile, MergeMap } from '../api'
import { Icon } from '../ui/icons'

const FILE_ROW = 52
const NODE_ROW = 34

type Row = { kind: 'file'; file: MapFile; y: number } | { kind: 'node'; file: MapFile; node: MapFile['nodes'][number]; y: number }

interface Props {
  map: MergeMap
  selected: string | null
  onSelect: (id: string) => void
}

/** Lists the same conflicts as the map with real buttons. Only the rows on screen are rendered. */
export function FileList({ map, selected, onSelect }: Props) {
  const [query, setQuery] = useState('')
  const [openOnly, setOpenOnly] = useState(false)
  const [scroll, setScroll] = useState(0)
  const [height, setHeight] = useState(600)
  const list = useRef<HTMLDivElement>(null)

  const { rows, total } = useMemo(() => {
    const needle = query.trim().toLowerCase()
    const result: Row[] = []
    let y = 0
    for (const file of map.files) {
      if (openOnly && file.conflicts === 0) continue
      const inPath = file.path.toLowerCase().includes(needle)
      const current = file.nodes.some((n) => n.id === selected)
      const nodes = file.nodes.filter((n) => (n.type === 'conflict' || n.type === 'resolved') && (inPath || n.name.toLowerCase().includes(needle)))
      if (needle && !inPath && nodes.length === 0) continue
      result.push({ kind: 'file', file, y })
      y += FILE_ROW
      if (current || (needle && !inPath) || map.files.length <= 12) {
        for (const node of nodes) {
          result.push({ kind: 'node', file, node, y })
          y += NODE_ROW
        }
      }
    }
    return { rows: result, total: y }
  }, [map, query, openOnly, selected])

  useEffect(() => {
    const element = list.current!
    const observer = new ResizeObserver(([entry]) => setHeight(entry.contentRect.height))
    observer.observe(element)
    return () => observer.disconnect()
  }, [])

  useEffect(() => {
    const row = rows.find((r) => r.kind === 'node' && r.node.id === selected)
    const element = list.current
    if (row && element && (row.y < element.scrollTop || row.y > element.scrollTop + element.clientHeight - NODE_ROW)) {
      element.scrollTop = row.y - element.clientHeight / 2
    }
  }, [rows, selected])

  const marker = rows.find((r) => r.kind === 'node' && r.node.id === selected)
  const visible = rows.filter((r) => r.y > scroll - 200 && r.y < scroll + height + 200)
  return (
    <nav className="files" aria-label="Files in this merge">
      <div className="files-tools">
        <div className="search">
          <Icon name="search" size={16} />
          <input type="search" placeholder="Find a file or function" aria-label="Find a file or function" value={query} onChange={(e) => setQuery(e.target.value)} />
        </div>
        <label className="switch"><input type="checkbox" role="switch" checked={openOnly} onChange={(e) => setOpenOnly(e.target.checked)} /> Only unresolved</label>
      </div>
      <div className="files-list" ref={list} onScroll={(event) => setScroll(event.currentTarget.scrollTop)}>
        <div className="files-rows" style={{ height: total }}>
          {marker && <span className="files-marker" style={{ height: NODE_ROW, translate: `0 ${marker.y}px` }} />}
          {visible.map((row) =>
            row.kind === 'file' ? (
              <button
                type="button"
                key={row.file.repo + row.file.path}
                className="file-row"
                style={{ translate: `0 ${row.y}px`, height: FILE_ROW }}
                title={row.file.path}
                onClick={() => {
                  const target = row.file.nodes.find((n) => n.type === 'conflict') ?? row.file.nodes[0]
                  if (target) onSelect(target.id)
                }}
              >
                <span className="badge" aria-hidden="true">{badge(row.file.path)}</span>
                <span className="file-name">{row.file.path.slice(row.file.path.lastIndexOf('/') + 1)}</span>
                <span className="file-folder">{row.file.path.slice(0, Math.max(0, row.file.path.lastIndexOf('/')))}</span>
                <FileState file={row.file} />
              </button>
            ) : (
              <button
                type="button"
                key={row.node.id}
                className="node-row"
                style={{ translate: `0 ${row.y}px`, height: NODE_ROW }}
                aria-current={row.node.id === selected}
                onClick={() => onSelect(row.node.id)}
              >
                <span className={`knot knot-${row.node.type}`} aria-hidden="true" />
                <span className="node-name">{row.node.name}</span>
                <span className="visually-hidden">{row.node.type === 'conflict' ? 'unresolved' : 'settled'}</span>
              </button>
            ),
          )}
        </div>
        {rows.length === 0 && <p className="quiet pad">No file or function matches.</p>}
      </div>
    </nav>
  )
}

/** The file extension says more in two letters than a generic icon. */
const badge = (path: string) => (/\.([a-z0-9]{1,4})$/i.exec(path)?.[1] ?? 'txt').toUpperCase()

/** A ring that fills as the file is settled, with what is left in the middle. */
function FileState({ file }: { file: MapFile }) {
  const total = file.conflicts + file.resolved
  const share = file.conflicts === 0 ? 1 : file.resolved / total
  return (
    <span className="ring" data-done={file.conflicts === 0 || undefined} role="img" aria-label={file.conflicts > 0 ? `${file.conflicts} unresolved` : file.kind === 'done' ? 'Done' : 'Settled'}>
      <svg viewBox="0 0 28 28" aria-hidden="true">
        <circle className="ring-track" cx="14" cy="14" r="12" />
        <circle className="ring-fill" cx="14" cy="14" r="12" pathLength={1} strokeDasharray={`${share} 1`} />
        {file.conflicts === 0 && <path className="ring-check" pathLength={1} d="m9 14.5 3.5 3.5 7-7.5" />}
      </svg>
      {file.conflicts > 0 && <b key={file.conflicts}>{file.conflicts}</b>}
    </span>
  )
}
