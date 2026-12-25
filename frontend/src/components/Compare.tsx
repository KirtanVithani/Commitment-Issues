import { useEffect, useMemo, useRef, useState } from 'react'
import { api, type CompareResult, type Repository } from '../api'
import { Inspector } from '../inspector/Inspector'
import { MapCanvas } from '../map/MapCanvas'
import { Icon } from '../ui/icons'
import { Count, Presence } from '../ui/motion'
import { Empty } from '../ui/Strands'

const noop = () => {}
const NONE: ReadonlySet<string> = new Set()

export function Compare({ repository, theme, motion }: { repository: Repository; theme: string; motion: boolean }) {
  const [refs, setRefs] = useState<string[]>([])
  const [ours, setOurs] = useState(repository.currentBranch)
  const [theirs, setTheirs] = useState(repository.incomingBranch === 'unknown' ? '' : repository.incomingBranch)
  const [result, setResult] = useState<CompareResult | null>(null)
  const [selected, setSelected] = useState<string | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [swaps, setSwaps] = useState(0)
  const latest = useRef(0)

  useEffect(() => {
    api.refs().then((list) => setRefs(list.map((r) => r.name)), noop)
  }, [])

  const run = async (event: React.FormEvent) => {
    event.preventDefault()
    const call = ++latest.current
    setBusy(true)
    setError('')
    setSelected(null)
    try {
      const next = await api.compare(ours.trim(), theirs.trim())
      if (call === latest.current) setResult(next)
    } catch (reason) {
      if (call === latest.current) setError((reason as Error).message)
    } finally {
      if (call === latest.current) setBusy(false)
    }
  }

  const map = useMemo(() => {
    if (!result) return null
    const files = result.map.files.toSorted((a, b) => Number(b.kind === 'will_conflict') - Number(a.kind === 'will_conflict'))
    return { ...result.map, files }
  }, [result])
  const file = map?.files.find((f) => f.nodes.some((n) => n.id === selected))
  const node = file?.nodes.find((n) => n.id === selected)
  const conflicts = result?.files.filter((f) => f.conflicts) ?? []
  const unmapped = conflicts.filter((f) => !map?.files.some((m) => m.path === f.path))

  return (
    <div className="compare view">
      <form className="compare-form" onSubmit={run}>
        <label className="field field-theirs"><span>Merge from</span><input list="refs" required value={theirs} onChange={(e) => setTheirs(e.target.value)} placeholder="Branch, tag or commit" /></label>
        <button
          type="button" className="icon-button swap" title="Swap the branches" aria-label="Swap the branches"
          onClick={() => { setOurs(theirs); setTheirs(ours); setSwaps(swaps + 1) }}
        >
          <span style={{ rotate: `${swaps * 180}deg` }}><Icon name="swap" /></span>
        </button>
        <label className="field field-ours"><span>Merge into</span><input list="refs" required value={ours} onChange={(e) => setOurs(e.target.value)} /></label>
        <datalist id="refs">{refs.map((r) => <option key={r} value={r} />)}</datalist>
        <button type="submit" className="primary" data-busy={busy || undefined} disabled={busy}><Icon name="preview" /> {busy ? 'Comparing' : 'Preview merge'}</button>
        {result && (
          <p className={conflicts.length === 0 ? 'verdict verdict-clean' : 'verdict'} role="status">
            <Icon name={conflicts.length === 0 ? 'check' : 'alert'} />
            {conflicts.length === 0
              ? <span>These branches merge cleanly. {result.files.length} files change.</span>
              : <span><b><Count value={conflicts.length} /></b> of {result.files.length} changed files {result.exact ? 'will' : 'may'} conflict</span>}
          </p>
        )}
      </form>
      <Presence>{error && <p className="notice problem" role="alert"><Icon name="alert" /> <span>{error}</span></p>}</Presence>
      {unmapped.length > 0 && (
        <p className="notice"><Icon name="file" /> <span>No code map for {unmapped.slice(0, 6).map((f) => f.path).join(', ')}{unmapped.length > 6 && ` and ${unmapped.length - 6} more`}. These are deleted, binary or not in a supported language.</span></p>
      )}
      {map && map.files.length > 0 ? (
        <div className="workspace">
          <MapCanvas map={map} selected={selected} drafts={NONE} theme={theme} motion={motion} onSelect={setSelected} />
          <Presence ms={220}>{file && node && (
            <Inspector
              file={file} node={node} repository={{ ...repository, currentBranch: ours, incomingBranch: theirs }} view="compare" model=""
              onEdit={noop} onAsk={noop} onStopAsking={noop} onOpenSettings={noop} onSettled={noop} onStage={noop} onUndo={async () => {}}
              onClose={() => setSelected(null)}
            />
          )}</Presence>
        </div>
      ) : (
        !error && !result && (
          <Empty state={busy ? 'loading' : 'calm'} title={busy ? 'Comparing the branches' : 'See the conflicts before you merge'}>
            <p>{busy ? 'Reading both sides and their common base' : 'Pick two branches. Nothing in your working folder changes.'}</p>
          </Empty>
        )
      )}
    </div>
  )
}
