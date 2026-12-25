import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { api, ApiError, branchName, type MapFile, type MapNode, type NodeDetail, type Repository, type Side, type Source, type Suggestion, type Usage } from '../api'
import { Icon, type IconName } from '../ui/icons'
import { Presence } from '../ui/motion'
import { Code } from './Code'

export interface Draft {
  status: 'asking' | 'ready' | 'failed'
  suggestion?: Suggestion
  error?: string
}

export interface Edit {
  source: Source
  text: string
}

interface Props {
  file: MapFile
  node: MapNode
  repository: Repository
  view: 'live' | 'compare'
  model: string
  draft?: Draft
  edit?: Edit
  onEdit: (edit: Edit | undefined) => void
  onAsk: () => void
  onStopAsking: () => void
  onOpenSettings: () => void
  onSettled: (outcome: { resolutionId?: string; remaining: number; warning?: string }) => void
  onStage: () => void
  onUndo: (resolutionId: string) => Promise<void>
  onClose: () => void
}

const CHOICES: { source: 'ours' | 'theirs' | 'both'; label: string; icon: IconName }[] = [
  { source: 'ours', label: 'Keep ours', icon: 'branch' },
  { source: 'theirs', label: 'Keep theirs', icon: 'branch' },
  { source: 'both', label: 'Keep both', icon: 'both' },
]

const SOURCE_TEXT: Record<string, string> = {
  ours: 'Kept our side',
  theirs: 'Kept their side',
  both: 'Kept both sides',
  base: 'Went back to the original',
  manual: 'Written by hand',
  ai: 'Written by the model and approved by you',
}

export function Inspector(props: Props) {
  const { file, node, view } = props
  const [loaded, setLoaded] = useState<{ id: string; detail?: NodeDetail; error?: string } | null>(null)
  const detail = loaded?.id === node.id ? loaded.detail : undefined
  const error = loaded?.id === node.id ? loaded.error : undefined

  // `file` is a new object after every scan, so this also reloads when the content changes.
  useEffect(() => {
    const controller = new AbortController()
    api.node(file, node, view, controller.signal).then(
      (next) => setLoaded({ id: node.id, detail: next }),
      (reason: Error) => {
        if (reason.name !== 'AbortError') setLoaded({ id: node.id, error: reason.message })
      },
    )
    return () => controller.abort()
  }, [file, node, view])

  return (
    <aside className="inspector" aria-label="Selected change">
      <header className="inspector-head">
        <span className={`node-mark knot knot-${node.type}`} key={node.id} aria-hidden="true" />
        <div className="inspector-title" key={`${node.id}-title`}>
          <h2>{node.type === 'conflict' && node.kind === 'Import' ? 'Imports' : node.name}</h2>
          <p>
            {describe(node)} in <span className="path">{file.path}</span>, line {node.line}
          </p>
        </div>
        <button type="button" className="icon-button" onClick={props.onClose} aria-label="Close" title="Close"><Icon name="close" /></button>
      </header>
      {view === 'live' && file.staged && file.conflicts === 0 && file.kind !== 'done' && (
        <div className="notice settled">
          <Icon name="check" />
          <span>Every conflict in this file is settled.</span>
          <button type="button" className="primary" onClick={props.onStage}>Mark as resolved</button>
        </div>
      )}
      {error && <p className="notice problem" role="alert"><Icon name="alert" /> <span>{error}</span></p>}
      {!error && !detail && <Skeleton />}
      {detail && <Body key={node.id} {...props} detail={detail} />}
    </aside>
  )
}

/** Shown only when the code takes long enough to notice. */
function Skeleton() {
  return (
    <div className="skeleton" role="status" aria-label="Loading the code">
      <span /><div><span /><span /></div><span />
    </div>
  )
}

function describe(node: MapNode): string {
  if (node.type === 'conflict') return node.kind === 'File' ? 'Whole-file conflict' : node.kind === 'Text' || node.kind === 'Import' ? 'Conflict' : `Conflict inside ${/^[aeiou]/i.test(node.kind) ? 'an' : 'a'} ${node.kind.toLowerCase()}`
  if (node.type === 'resolved') return 'Settled conflict'
  if (node.type === 'overlap') return `${node.kind} changed on both sides`
  return `${node.kind} ${node.change ?? 'changed'} on ${node.type === 'ours' ? 'our' : 'their'} side`
}

function Body(props: Props & { detail: NodeDetail }) {
  const { node, file, detail } = props
  if (node.type === 'conflict' && node.region) return <ConflictBody {...props} />
  if (node.type === 'conflict') return <FileChoice {...props} />
  if (node.type === 'resolved') return <SettledBody {...props} />
  if (node.type === 'overlap')
    return (
      <div className="inspector-body">
        <Fork {...props} />
        <p className="quiet">
          {props.view === 'compare'
            ? 'Both branches edit this symbol. Check the combined result when you merge.'
            : 'Git merged these edits without a conflict because they touch different lines. Check that they still make sense together.'}
        </p>
        <Mentions repo={file.repo} name={node.name} />
      </div>
    )
  const after = node.type === 'ours' ? detail.ours : detail.theirs
  return (
    <div className="inspector-body">
      {detail.hasBase && node.change !== 'deleted' && (
        <Panel title="Before"><Code text={detail.base} language={file.language} /></Panel>
      )}
      <Panel title={node.change === 'deleted' ? 'Deleted code' : 'After'} side={node.type === 'ours' ? 'ours' : 'theirs'}>
        <Code
          text={node.change === 'deleted' ? detail.base : after}
          against={detail.hasBase && node.change !== 'deleted' ? detail.base : undefined}
          language={file.language}
          tone={node.type === 'ours' ? 'ours' : 'theirs'}
        />
      </Panel>
      <Mentions repo={file.repo} name={node.name} />
    </div>
  )
}

function Panel({ title, side, children }: { title: ReactNode; side?: Side; children: ReactNode }) {
  return (
    <section className={side ? `panel panel-${side}` : 'panel'}>
      <h3>{title}</h3>
      {children}
    </section>
  )
}

/** Base above, the two sides below it, joined by the same strands the map uses. */
function Fork({ detail, file, repository, edit }: Props & { detail: NodeDetail }) {
  const base = detail.hasBase ? detail.base : undefined
  return (
    <div className="fork" data-pick={edit?.source}>
      <div className="fork-base">
        <Panel title={<><Icon name="merge" size={15} /> Where both started</>}>
          {detail.hasBase ? (
            <Code text={detail.base} language={file.language} empty="These lines did not exist yet." />
          ) : (
            <p className="code-empty">Git has no common version of these lines.</p>
          )}
        </Panel>
      </div>
      <Strands direction="split" />
      <div className="fork-sides">
        <Panel side="ours" title={<><Icon name="branch" size={15} /> <b>{branchName(repository.currentBranch)}</b> ours</>}>
          <Code text={detail.ours} against={base} language={file.language} tone="ours" empty="Our side removed these lines." />
        </Panel>
        <Panel side="theirs" title={<><Icon name="branch" size={15} /> <b>{branchName(repository.incomingBranch)}</b> theirs</>}>
          <Code text={detail.theirs} against={base} language={file.language} tone="theirs" empty="Their side removed these lines." />
        </Panel>
      </div>
    </div>
  )
}

/** The side that was picked keeps flowing into the result; the other one fades. */
function Strands({ direction, pick }: { direction: 'split' | 'join'; pick?: Source }) {
  const path = (x: number) => (direction === 'split' ? `M50 0 C50 16 ${x} 12 ${x} 28` : `M${x} 0 C${x} 16 50 12 50 28`)
  return (
    <svg className={`strands strands-${direction}`} data-pick={pick} viewBox="0 0 100 28" preserveAspectRatio="none" aria-hidden="true">
      <path className="strand strand-theirs" pathLength={1} d={path(75)} />
      <path className="strand strand-ours" pathLength={1} d={path(25)} />
      <path className="strand-flow strand-theirs" d={path(75)} />
      <path className="strand-flow strand-ours" d={path(25)} />
    </svg>
  )
}

function ConflictBody(props: Props & { detail: NodeDetail }) {
  const { file, detail, draft, edit, onEdit, onAsk, onSettled } = props
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const editor = useRef<HTMLTextAreaElement>(null)
  const result = useRef<HTMLDivElement>(null)

  const pick = useCallback(
    (source: 'ours' | 'theirs' | 'both') => {
      const join = detail.ours && detail.theirs ? '\n' : ''
      onEdit({ source, text: source === 'ours' ? detail.ours : source === 'theirs' ? detail.theirs : detail.ours + join + detail.theirs })
      setError('')
      requestAnimationFrame(() => result.current?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }))
    },
    [detail, onEdit],
  )

  const write = useCallback(async () => {
    if (!edit || busy) return
    setBusy(true)
    setError('')
    try {
      const outcome = await api.resolve(file, {
        region: detail.region!,
        contentHash: detail.contentHash ?? '',
        source: edit.source,
        content: edit.text,
      })
      const failedCheck = outcome.validationStatus && !['passed', 'not_run'].includes(outcome.validationStatus)
      onSettled({
        resolutionId: outcome.resolutionId,
        remaining: outcome.remaining,
        warning: failedCheck ? `Saved, but your validation command did not pass. ${outcome.validationOutput ?? ''}` : outcome.syntaxWarning,
      })
    } catch (reason) {
      setError(
        reason instanceof ApiError && reason.code === 'STALE_FILE'
          ? 'This file changed on disk after it was read, so nothing was written. Rescan to load the current version.'
          : (reason as Error).message,
      )
      setBusy(false)
    }
  }, [busy, detail, edit, file, onSettled])

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      const typing = event.target instanceof HTMLElement && event.target.closest('input, textarea, select, dialog')
      if (event.key === 'Enter' && (event.ctrlKey || event.metaKey)) {
        event.preventDefault()
        void write()
        return
      }
      if (typing || event.ctrlKey || event.metaKey || event.altKey) return
      if (event.key === '1') pick('ours')
      else if (event.key === '2') pick('theirs')
      else if (event.key === '3') pick('both')
      else if (event.key === 'a') onAsk()
      else if (event.key === 'e' && edit) {
        event.preventDefault()
        editor.current?.focus()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [edit, onAsk, pick, write])

  return (
    <>
      <div className="inspector-body">
        <Fork {...props} />
        <Strands direction="join" pick={edit?.source} />
        <div className="result" ref={result} data-ready={edit ? true : undefined}>
          <h3>Result</h3>
          <div className="choices" role="group" aria-label="Choose the result">
            {CHOICES.map(({ source, label, icon }, i) => (
              <button key={source} type="button" className={`choice choice-${source}`} aria-pressed={edit?.source === source} onClick={() => pick(source)}>
                <Icon name={icon} /> <span>{label}</span> <kbd>{i + 1}</kbd>
              </button>
            ))}
            <button type="button" className="choice choice-ai" aria-pressed={edit?.source === 'ai'} data-busy={draft?.status === 'asking' || undefined} onClick={onAsk} disabled={draft?.status === 'asking'}>
              <Icon name="spark" /> <span>Ask the model</span> <kbd>A</kbd>
            </button>
          </div>
          <ModelAnswer {...props} />
          {edit ? (
            <div className="seam">
              {detail.before && detail.before.length > 0 && <pre className="seam-context">{detail.before.slice(-3).join('\n')}</pre>}
              <textarea
                ref={editor}
                spellCheck={false}
                aria-label="Merged code"
                value={edit.text}
                rows={Math.min(24, Math.max(3, edit.text.split('\n').length))}
                onChange={(event) => onEdit({ source: edit.source === 'ai' ? 'ai' : 'manual', text: event.target.value })}
              />
              {detail.after && detail.after.length > 0 && <pre className="seam-context">{detail.after.slice(0, 3).join('\n')}</pre>}
            </div>
          ) : (
            <p className="quiet">Pick a starting point above. You can edit the text before it is saved.</p>
          )}
        </div>
        {props.node.kind !== 'Import' && props.node.kind !== 'Text' && <Mentions repo={file.repo} name={props.node.name} />}
        <Prompt file={file} region={detail.region!} />
      </div>
      <footer className="inspector-foot">
        <Presence>{error && <p className="foot-error" role="alert"><Icon name="alert" /> <span>{error}</span></p>}</Presence>
        <button type="button" className="primary" data-busy={busy || undefined} disabled={!edit || busy} onClick={() => void write()}>
          <Icon name="check" /> {busy ? 'Writing' : 'Write to file'}
        </button>
        <span className="quiet">{edit?.text === '' ? 'This removes the lines from both sides.' : 'You can undo this.'}</span>
      </footer>
    </>
  )
}

function ModelAnswer({ draft, model, onEdit, onAsk, onStopAsking, onOpenSettings }: Props) {
  if (!draft) return null
  if (draft.status === 'asking')
    return (
      <div className="answer" key="asking">
        <div className="thinking" aria-hidden="true"><span /><span /><span /></div>
        <p>{model} is merging this conflict. Local models can take a minute.</p>
        <button type="button" onClick={onStopAsking}><Icon name="stop" /> Stop</button>
      </div>
    )
  if (draft.status === 'failed')
    return (
      <div className="answer answer-failed" key="failed" role="alert">
        <p>{draft.error}</p>
        <div className="answer-actions">
          <button type="button" onClick={onAsk}><Icon name="refresh" /> Try again</button>
          <button type="button" onClick={onOpenSettings}><Icon name="chip" /> Change model</button>
        </div>
      </div>
    )
  const answer = draft.suggestion!
  return (
    <div className="answer" key="ready">
      <p>{answer.explanation}</p>
      {answer.findings?.map((finding) => (
        <p key={finding.check} className="problem-text">Check this: {finding.details ?? finding.check}</p>
      ))}
      <div className="score">
        <span className="score-bar"><span style={{ width: `${Math.min(100, answer.score)}%` }} /></span>
        <span className="quiet">{answer.score >= 100 ? 'All automatic checks passed' : `Automatic checks: ${answer.score} out of 100`}</span>
      </div>
      <p className="quiet">{answer.model} answered in {(answer.millis / 1000).toFixed(1)} s</p>
      <button type="button" onClick={() => onEdit({ source: 'ai', text: answer.code })}><Icon name="check" /> Use this answer</button>
    </div>
  )
}

function FileChoice({ file, node, detail, onSettled }: Props & { detail: NodeDetail }) {
  const [busy, setBusy] = useState<Side | null>(null)
  const [error, setError] = useState('')
  const deletedBy: Side | null = node.change === 'deleted_by_ours' ? 'ours' : node.change === 'deleted_by_theirs' ? 'theirs' : null
  const choose = async (side: Side) => {
    setBusy(side)
    setError('')
    try {
      await api.choose(file, side)
      onSettled({ remaining: 0 })
    } catch (reason) {
      setError((reason as Error).message)
      setBusy(null)
    }
  }
  const label = (side: Side) => {
    if (deletedBy === null) return side === 'ours' ? 'Keep our file' : 'Keep their file'
    return deletedBy === side ? 'Delete the file' : 'Keep the changed file'
  }
  const kept: Side = deletedBy === 'ours' ? 'theirs' : 'ours'
  return (
    <>
      <div className="inspector-body">
        <p>
          {deletedBy === null
            ? 'Git cannot merge this kind of file line by line, so one side has to win.'
            : `${deletedBy === 'ours' ? 'Our' : 'Their'} side deleted this file while the other side kept changing it.`}
        </p>
        {deletedBy && (
          <Panel title="The changed file" side={kept}>
            <Code text={kept === 'ours' ? detail.ours : detail.theirs} against={detail.base} language={file.language} tone={kept} />
          </Panel>
        )}
      </div>
      <footer className="inspector-foot">
        <Presence>{error && <p className="foot-error" role="alert"><Icon name="alert" /> <span>{error}</span></p>}</Presence>
        {(['ours', 'theirs'] as const).map((side) => (
          <button key={side} type="button" className={`choice choice-${side}`} disabled={busy !== null} onClick={() => void choose(side)}>
            <Icon name={deletedBy === side ? 'close' : 'file'} /> {label(side)}
          </button>
        ))}
        <span className="quiet">This also marks the file as resolved in Git.</span>
      </footer>
    </>
  )
}

function SettledBody(props: Props & { detail: NodeDetail }) {
  const { node, file, detail, onUndo } = props
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  if (!node.resolution) return <p className="pad">{SOURCE_TEXT[node.source ?? ''] ?? 'This file is settled.'}</p>
  const undo = async () => {
    setBusy(true)
    setError('')
    try {
      await onUndo(node.resolution!)
    } catch (reason) {
      setError((reason as Error).message)
      setBusy(false)
    }
  }
  return (
    <>
      <div className="inspector-body">
        <Panel title={SOURCE_TEXT[node.source ?? ''] ?? 'Written to the file'}>
          <Code text={detail.result ?? ''} language={file.language} empty="The lines were removed." />
        </Panel>
        <details>
          <summary><Icon name="chevron" size={16} /> Show what it replaced</summary>
          <Fork {...props} />
        </details>
      </div>
      {file.kind !== 'done' && (
        <footer className="inspector-foot">
          <Presence>{error && <p className="foot-error" role="alert"><Icon name="alert" /> <span>{error}</span></p>}</Presence>
          <button type="button" className="undo" data-busy={busy || undefined} disabled={!detail.canUndo || busy} onClick={() => void undo()}><Icon name="undo" /> {busy ? 'Undoing' : 'Undo'}</button>
          {!detail.canUndo && <span className="quiet">Undo newer changes to this file first.</span>}
        </footer>
      )}
    </>
  )
}

function Mentions({ repo, name }: { repo: string; name: string }) {
  const [usages, setUsages] = useState<Usage[] | null>(null)
  useEffect(() => {
    const controller = new AbortController()
    api.usages(repo, name, controller.signal).then(setUsages, () => {})
    return () => controller.abort()
  }, [repo, name])
  if (!usages || usages.length === 0) return null
  const files = new Set(usages.map((u) => u.file)).size
  return (
    <details>
      <summary><Icon name="chevron" size={16} />
        {name} appears on {usages.length >= 200 ? 'at least 200' : usages.length} {usages.length === 1 ? 'line' : 'lines'} in {files} {files === 1 ? 'file' : 'files'}
      </summary>
      <ul className="mentions">
        {usages.map((usage) => (
          <li key={`${usage.file}:${usage.line}`}>
            <span className="path">{usage.file}:{usage.line}</span>
            <code>{usage.text}</code>
          </li>
        ))}
      </ul>
    </details>
  )
}

function Prompt({ file, region }: { file: MapFile; region: string }) {
  const [prompt, setPrompt] = useState<{ prompt: string; tokens: number } | null>(null)
  return (
    <details
      onToggle={(event) => {
        if (event.currentTarget.open && !prompt) api.prompt(file, region).then(setPrompt, () => {})
      }}
    >
      <summary><Icon name="chevron" size={16} /> What the model would see</summary>
      {prompt && (
        <>
          <p className="quiet">About {prompt.tokens.toLocaleString()} tokens, plus the three versions above.</p>
          <Code text={prompt.prompt} language="" />
        </>
      )}
    </details>
  )
}
