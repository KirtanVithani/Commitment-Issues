import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { flushSync } from 'react-dom'
import { api, branchName, type AISettings, type MapFile, type MapNode, type MergeMap, type Provider } from './api'
import { Activity } from './components/Activity'
import { Compare } from './components/Compare'
import { FileList } from './components/FileList'
import { Settings } from './components/Settings'
import { Inspector, type Draft, type Edit } from './inspector/Inspector'
import { openConflicts } from './map/layout'
import { MapCanvas } from './map/MapCanvas'
import { Confirm } from './ui/Confirm'
import { Icon, type IconName } from './ui/icons'
import { Count, motionOn, Presence, saveMotion, useSlider } from './ui/motion'
import { Empty, Logo } from './ui/Strands'
import { useWorkspace } from './useWorkspace'

type View = 'merge' | 'preview' | 'activity'
const VIEWS: { id: View; label: string; icon: IconName }[] = [
  { id: 'merge', label: 'This merge', icon: 'merge' },
  { id: 'preview', label: 'Preview a merge', icon: 'preview' },
  { id: 'activity', label: 'Activity', icon: 'activity' },
]
const DRAFTS_AT_ONCE = 2
const CONFIRM_ABOVE = 25
const TOAST_MS = 7000
/** Up to this many conflicts, the meter shows one cell for each. */
const CELLS = 48

const viewFromHash = (): View => VIEWS.find((v) => v.id === location.hash.slice(1))?.id ?? 'merge'

function initialTheme(): 'light' | 'dark' {
  try {
    const saved = localStorage.getItem('theme')
    if (saved === 'light' || saved === 'dark') return saved
  } catch {
    // Storage can be blocked; the system preference still applies.
  }
  return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
}

export function App() {
  const { data, progress, offline, refresh } = useWorkspace()
  const [view, setView] = useState<View>(viewFromHash)
  const [theme, setTheme] = useState(initialTheme)
  const [selected, setSelected] = useState<string | null>(null)
  const [message, setMessage] = useState<{ text: string; problem?: boolean } | null>(null)
  const [drafts, setDrafts] = useState<Record<string, Draft>>({})
  const [edits, setEdits] = useState<Record<string, Edit>>({})
  const [ai, setAI] = useState<{ current: AISettings; providers: Provider[] } | null>(null)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [confirming, setConfirming] = useState(false)
  const [motion, setMotion] = useState(motionOn)
  const views = useSlider<HTMLElement>(view)
  const asking = useRef(new Map<string, AbortController>())

  const map = data?.data
  const conflicts = useMemo(() => (map ? openConflicts(map) : []), [map])
  const settled = useMemo(() => map?.files.reduce((sum, f) => sum + f.resolved, 0) ?? 0, [map])
  const byId = useMemo(() => {
    const index = new Map<string, { file: MapFile; node: MapNode }>()
    for (const file of map?.files ?? []) for (const node of file.nodes) index.set(node.id, { file, node })
    return index
  }, [map])
  const current = selected ? byId.get(selected) : undefined
  const ready = useMemo(() => new Set(Object.keys(drafts).filter((id) => drafts[id].status === 'ready')), [drafts])
  const askingCount = Object.values(drafts).filter((d) => d.status === 'asking').length

  useEffect(() => {
    document.documentElement.dataset.theme = theme
    try {
      localStorage.setItem('theme', theme)
    } catch {
      // Losing the preference is harmless.
    }
  }, [theme])

  useEffect(() => {
    const onHash = () => setView(viewFromHash())
    window.addEventListener('hashchange', onHash)
    return () => window.removeEventListener('hashchange', onHash)
  }, [])

  useEffect(() => {
    api.ai().then(setAI, () => {})
  }, [])

  useEffect(() => {
    if (!message || message.problem) return
    const timer = setTimeout(() => setMessage(null), TOAST_MS)
    return () => clearTimeout(timer)
  }, [message])

  const switchTheme = (event: React.MouseEvent) => {
    const next = theme === 'dark' ? 'light' : 'dark'
    if (!motionOn() || !document.startViewTransition) {
      setTheme(next)
      return
    }
    const root = document.documentElement
    root.style.setProperty('--from-x', `${event.clientX}px`)
    root.style.setProperty('--from-y', `${event.clientY}px`)
    document.startViewTransition(() => flushSync(() => setTheme(next)))
  }

  const step = useCallback(
    (direction: 1 | -1) => {
      if (conflicts.length === 0) return
      const index = conflicts.findIndex((c) => c.node.id === selected)
      const next = index < 0 ? (direction === 1 ? 0 : conflicts.length - 1) : (index + direction + conflicts.length) % conflicts.length
      setSelected(conflicts[next].node.id)
    },
    [conflicts, selected],
  )

  // The server caches what it reads, so asking early makes the next conflict open at once.
  useEffect(() => {
    const index = conflicts.findIndex((c) => c.node.id === selected)
    const next = conflicts[index + 1]
    if (index < 0 || !next) return
    const controller = new AbortController()
    const timer = setTimeout(() => api.node(next.file, next.node, 'live', controller.signal).catch(() => {}), 200)
    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [conflicts, selected])

  useEffect(() => {
    if (view !== 'merge') return
    const onKey = (event: KeyboardEvent) => {
      if (event.ctrlKey || event.metaKey || event.altKey) return
      if (event.target instanceof HTMLElement && event.target.closest('input, textarea, select, dialog')) return
      if (event.key === 'j') step(1)
      else if (event.key === 'k') step(-1)
      else if (event.key === 'Escape') setSelected(null)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [step, view])

  const ask = useCallback(async (file: MapFile, node: MapNode) => {
    if (!node.region || asking.current.has(node.id)) return
    const controller = new AbortController()
    asking.current.set(node.id, controller)
    setDrafts((d) => ({ ...d, [node.id]: { status: 'asking' } }))
    try {
      const suggestion = await api.suggest(file, node.region, controller.signal)
      setDrafts((d) => ({ ...d, [node.id]: { status: 'ready', suggestion } }))
      setEdits((e) => (e[node.id] ? e : { ...e, [node.id]: { source: 'ai', text: suggestion.code } }))
    } catch (reason) {
      setDrafts(({ [node.id]: _, ...rest }) =>
        controller.signal.aborted ? rest : { ...rest, [node.id]: { status: 'failed', error: (reason as Error).message } },
      )
      throw reason
    } finally {
      asking.current.delete(node.id)
    }
  }, [])

  const modelName = ai ? ai.current.model || 'No model' : ''
  const undrafted = conflicts.filter((c) => c.node.region && drafts[c.node.id]?.status !== 'ready')
  const askAll = async () => {
    setConfirming(false)
    const queue = [...undrafted]
    let failure = ''
    const worker = async () => {
      for (let next = queue.shift(); next && !failure; next = queue.shift()) {
        try {
          await ask(next.file, next.node)
        } catch (reason) {
          failure = (reason as Error).name === 'AbortError' ? 'Stopped.' : (reason as Error).message
        }
      }
    }
    await Promise.all(Array.from({ length: DRAFTS_AT_ONCE }, worker))
    setMessage(failure ? { text: failure, problem: true } : { text: 'Drafts are ready. Open each marked knot to review it. Nothing has been written yet.' })
  }

  const stopAsking = () => asking.current.forEach((controller) => controller.abort())

  const run = async (action: () => Promise<unknown>) => {
    try {
      await action()
    } catch (reason) {
      setMessage({ text: (reason as Error).message, problem: true })
    }
  }

  const onSettled = async (outcome: { resolutionId?: string; remaining: number; warning?: string }) => {
    if (!current) return
    const { file } = current
    const index = conflicts.findIndex((c) => c.node.id === current.node.id)
    const rest = conflicts.filter((c) => c.node.id !== current.node.id)
    const next = rest.slice(index).concat(rest.slice(0, index))
    const inFile = next.find((c) => c.file.path === file.path)
    await refresh()
    setMessage(outcome.warning ? { text: outcome.warning, problem: true } : null)
    if (inFile) setSelected(inFile.node.id)
    else if (outcome.resolutionId) setSelected(null)
    else setSelected(next[0]?.node.id ?? null)
    if (!inFile && outcome.resolutionId) pendingResolution.current = outcome.resolutionId
  }

  const pendingResolution = useRef<string | null>(null)
  useEffect(() => {
    if (!pendingResolution.current) return
    for (const { node } of byId.values()) {
      if (node.resolution === pendingResolution.current) {
        pendingResolution.current = null
        setSelected(node.id)
        return
      }
    }
  }, [byId, selected])

  const stage = (file: MapFile) =>
    run(async () => {
      await api.stage(file)
      await refresh()
      setSelected(conflicts[0]?.node.id ?? null)
    })

  const busy = progress.state === 'scanning' || progress.state === 'analyzing'
  const total = conflicts.length + settled
  const repository = data?.repository
  const finished = Boolean(map && map.files.length > 0 && map.files.every((f) => f.kind === 'done'))

  const share = progress.total > 0 ? progress.done / progress.total : 0
  const problem = offline
    ? 'Lost the connection to the local server. It reconnects by itself once `ci serve` is running.'
    : progress.state === 'failed' || progress.state === 'ready'
      ? progress.message
      : ''

  return (
    <div className="app">
      <header className="top">
        <div className="brand">
          <Logo busy={busy} />
          <h1>Commitment Issues</h1>
        </div>
        <nav className="views" aria-label="Views" ref={views}>
          {VIEWS.map((v) => (
            <a key={v.id} href={`#${v.id}`} aria-current={v.id === view ? 'page' : undefined}><Icon name={v.icon} /> {v.label}</a>
          ))}
        </nav>
        <div className="top-actions">
          <button type="button" className="model" onClick={() => setSettingsOpen(true)} disabled={!ai} title="Choose a local model or use an API key">
            <Icon name={ai && !ai.providers.find((p) => p.id === ai.current.provider)?.local ? 'key' : 'chip'} />
            <span className="model-name">{modelName || 'Model'}</span>
          </button>
          <button type="button" className="icon-button" data-busy={busy || undefined} title="Rescan" aria-label="Rescan" onClick={() => void run(async () => { await api.rescan(); await refresh() })} disabled={busy}>
            <Icon name="refresh" />
          </button>
          <button
            type="button" className="icon-button" title={motion ? 'Pause motion' : 'Play motion'} aria-label={motion ? 'Pause motion' : 'Play motion'}
            onClick={() => { saveMotion(!motion); setMotion(!motion) }}
          >
            <Icon key={String(motion)} name={motion ? 'pause' : 'play'} />
          </button>
          <button type="button" className="icon-button" title={theme === 'dark' ? 'Light theme' : 'Dark theme'} aria-label={theme === 'dark' ? 'Light theme' : 'Dark theme'} onClick={switchTheme}>
            <Icon key={theme} name={theme === 'dark' ? 'sun' : 'moon'} />
          </button>
        </div>
        <div className="load" data-busy={busy || undefined} style={{ '--share': share } as React.CSSProperties} />
      </header>

      <Presence>{problem && <p className="notice problem" role="alert"><Icon name="alert" /> <span>{problem}</span></p>}</Presence>

      {view === 'merge' && (
        <div className="view" key="merge">
          {map && map.files.length > 0 && repository && (
            <div className="summary">
              <div className="route">
                <span className="branch branch-theirs" title="Incoming branch"><Icon name="branch" size={16} /> <span>{branchName(repository.incomingBranch)}</span></span>
                <svg className="route-line" viewBox="0 0 56 20" role="img" aria-label="merges into"><path className="route-track" d="M2 10h50" /><path className="route-flow" d="M2 10h50" /><path className="route-head" d="m46 4 7 6-7 6" /></svg>
                <span className="branch branch-ours" title="Current branch"><Icon name="branch" size={16} /> <span>{repository.currentBranch}</span></span>
              </div>
              <Meter map={map} settled={settled} total={total} selected={selected} onSelect={setSelected} />
              <div className="summary-actions">
                {askingCount > 0 ? (
                  <button type="button" className="asking" onClick={stopAsking}><Icon name="stop" /> Stop drafting</button>
                ) : (
                  undrafted.length > 0 && (
                    <button type="button" onClick={() => (undrafted.length > CONFIRM_ABOVE ? setConfirming(true) : void askAll())}><Icon name="spark" /> Draft {undrafted.length} with the model</button>
                  )
                )}
                {conflicts.length > 0 && <button type="button" className="primary" onClick={() => step(1)}>Next conflict <kbd>J</kbd> <Icon name="next" /></button>}
              </div>
            </div>
          )}
          <Presence>
            {finished && <p className="notice settled"><Icon name="check" /> <span>Every file is marked as resolved. Finish the merge with <code>git commit</code>.</span></p>}
          </Presence>
          {map && map.files.length > 0 && repository ? (
            <div className="workspace">
              <FileList map={map} selected={selected} onSelect={setSelected} />
              <div className="map-area">
                <MapCanvas map={map} selected={selected} drafts={ready} theme={theme} motion={motion} onSelect={setSelected} />
                <Legend />
              </div>
              <Presence ms={220}>
                {current && (
                  <Inspector
                    file={current.file}
                    node={current.node}
                    repository={repository}
                    view="live"
                    model={modelName}
                    draft={drafts[current.node.id]}
                    edit={edits[current.node.id]}
                    onEdit={(edit) => setEdits(({ [current.node.id]: _, ...rest }) => (edit ? { ...rest, [current.node.id]: edit } : rest))}
                    onAsk={() => void ask(current.file, current.node).catch(() => {})}
                    onStopAsking={() => asking.current.get(current.node.id)?.abort()}
                    onOpenSettings={() => setSettingsOpen(true)}
                    onSettled={(outcome) => void run(() => onSettled(outcome))}
                    onStage={() => void stage(current.file)}
                    onUndo={async (id) => {
                      await api.undo(current.file, id)
                      await refresh()
                      setSelected(null)
                    }}
                    onClose={() => setSelected(null)}
                  />
                )}
              </Presence>
            </div>
          ) : busy || !data ? (
            <Empty key="loading" state="loading" progress={share} title="Reading the merge">
              <p>{progress.total > 0 ? <><Count value={progress.done} /> of {progress.total} conflicted files</> : 'Looking for conflicts'}</p>
            </Empty>
          ) : (
            <Empty key="calm" state="calm" title="No conflicts here">
              <p>Start a merge and rescan, or preview one before you commit to it. To try the tool, run <code>ci demo</code>.</p>
              <a className="button primary" href="#preview"><Icon name="preview" /> Preview a merge</a>
            </Empty>
          )}
        </div>
      )}
      {view === 'preview' && repository && <Compare key={repository.path} repository={repository} theme={theme} motion={motion} />}
      {view === 'activity' && <Activity revision={data?.revision ?? 0} />}

      <div className="toasts" aria-live="polite">
        <Presence>
          {message && (
            <div className={message.problem ? 'toast toast-problem' : 'toast'} role={message.problem ? 'alert' : 'status'}>
              <Icon name={message.problem ? 'alert' : 'check'} />
              <p>{message.text}</p>
              <button type="button" className="icon-button" onClick={() => setMessage(null)} aria-label="Dismiss"><Icon name="close" size={16} /></button>
            </div>
          )}
        </Presence>
      </div>
      <Confirm
        open={confirming}
        title={`Draft ${undrafted.length} conflicts?`}
        action={`Send ${undrafted.length} questions`}
        onConfirm={() => void askAll()}
        onClose={() => setConfirming(false)}
      >
        Each conflict is a separate question to {modelName}. A paid API key is charged for every one. Nothing is written to your files.
      </Confirm>
      {settingsOpen && ai && (
        <Settings {...ai} onSaved={(saved) => { setAI({ ...ai, current: saved }); setMessage({ text: `Now using ${saved.model}.` }) }} onClose={() => setSettingsOpen(false)} />
      )}
    </div>
  )
}

interface MeterProps {
  map: MergeMap
  settled: number
  total: number
  selected: string | null
  onSelect: (id: string) => void
}

/** One cell per conflict in map order, or a plain bar when there are too many to tell apart. */
function Meter({ map, settled, total, selected, onSelect }: MeterProps) {
  const cells = total <= CELLS ? map.files.flatMap((f) => f.nodes.filter((n) => n.type === 'conflict' || n.type === 'resolved')) : []
  return (
    <div className="meter">
      <p className="meter-text">
        <b><Count value={settled} /></b> of {total.toLocaleString()} settled
      </p>
      {cells.length > 0 ? (
        <div className="cells">
          {cells.map((node, i) => (
            <button
              type="button" key={node.id} tabIndex={-1} className={`cell cell-${node.type}`} style={{ '--i': i } as React.CSSProperties}
              data-current={node.id === selected || undefined} title={node.name} aria-label={`${node.name}, ${node.type === 'conflict' ? 'unresolved' : 'settled'}`}
              onClick={() => onSelect(node.id)}
            />
          ))}
        </div>
      ) : (
        <div className="bar" role="progressbar" aria-label="Conflicts settled" aria-valuemin={0} aria-valuemax={total} aria-valuenow={settled}>
          <span style={{ scale: `${total ? settled / total : 0} 1` }} />
        </div>
      )}
    </div>
  )
}

function Legend() {
  return (
    <ul className="legend" aria-label="Legend">
      <li><span className="knot knot-conflict" /> Conflict</li>
      <li><span className="knot knot-resolved" /> Settled</li>
      <li><span className="knot knot-overlap" /> Both changed, merged by Git</li>
      <li><span className="knot knot-ours" /> Ours only</li>
      <li><span className="knot knot-theirs" /> Theirs only</li>
      <li><span className="call" /> Calls</li>
    </ul>
  )
}
