import { useEffect, useRef, useState } from 'react'
import { api, type AISettings, type AIUpdate, type Provider } from '../api'
import { Icon } from '../ui/icons'
import { useSlider } from '../ui/motion'

interface Props {
  current: AISettings
  providers: Provider[]
  onSaved: (settings: AISettings) => void
  onClose: () => void
}

type Status = { kind: 'ok' | 'problem' | 'busy'; text: string } | null

export function Settings({ current, providers, onSaved, onClose }: Props) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [form, setForm] = useState<AIUpdate>({
    provider: current.provider,
    model: current.model,
    baseUrl: current.baseUrl,
    apiKey: '',
    rememberKey: current.rememberKey,
    timeoutSeconds: current.timeoutSeconds,
  })
  const [running, setRunning] = useState<Record<string, string[]>>({})
  const [listing, setListing] = useState<{ key: string; models: string[]; note: string } | null>(null)
  const [status, setStatus] = useState<Status>(null)

  const provider = providers.find((p) => p.id === form.provider)!
  const kinds = useSlider<HTMLDivElement>(provider.local)
  const list = useSlider<HTMLDivElement>(form.provider)
  const savedKey = current.hasKey && form.provider === current.provider && form.baseUrl === current.baseUrl
  const canList = provider.local || savedKey || form.apiKey.length > 0
  const change = (patch: Partial<AIUpdate>) => {
    setForm((f) => ({ ...f, ...patch }))
    setStatus(null)
  }

  useEffect(() => {
    dialog.current?.showModal()
    api.detectAI().then((found) => setRunning(Object.fromEntries(found.map((f) => [f.id, f.models ?? []]))), () => {})
  }, [])

  const choose = (next: Provider) => {
    const found = running[next.id]
    change({
      provider: next.id,
      baseUrl: next.id === current.provider ? current.baseUrl : next.baseUrl,
      model: next.id === current.provider ? current.model : (found && !found.includes(next.defaultModel ?? '') ? found[0] : next.defaultModel) ?? '',
      apiKey: '',
      rememberKey: next.id === current.provider ? current.rememberKey : true,
      timeoutSeconds: next.local ? Math.max(form.timeoutSeconds, 180) : 60,
    })
  }

  const { provider: providerId, baseUrl, apiKey } = form
  const listingKey = `${providerId}|${baseUrl}|${apiKey}`
  const models = listing?.key === listingKey ? listing.models : []
  const modelNote = !canList ? 'Enter a key to see the available models.' : listing?.key === listingKey ? listing.note : 'Looking up models'

  useEffect(() => {
    if (!canList) return
    const controller = new AbortController()
    const timer = setTimeout(() => {
      const update = { provider: providerId, baseUrl, apiKey, model: '', rememberKey: false, timeoutSeconds: 15 }
      api.models(update, controller.signal).then(
        (list) => {
          const note = list?.length ? `${list.length} available` : 'This provider lists no models. Type the name yourself.'
          setListing({ key: listingKey, models: list ?? [], note })
        },
        (reason: Error) => {
          if (reason.name !== 'AbortError') setListing({ key: listingKey, models: [], note: reason.message })
        },
      )
    }, 500)
    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [providerId, baseUrl, apiKey, canList, listingKey])

  const test = async () => {
    setStatus({ kind: 'busy', text: 'Asking the model to merge a tiny conflict' })
    try {
      const { millis } = await api.testAI(form)
      setStatus({ kind: 'ok', text: `It works. The model answered in ${(millis / 1000).toFixed(1)} s.` })
    } catch (reason) {
      setStatus({ kind: 'problem', text: (reason as Error).message })
    }
  }

  const save = async (event: React.FormEvent) => {
    event.preventDefault()
    try {
      onSaved(await api.saveAI(form))
      onClose()
    } catch (reason) {
      setStatus({ kind: 'problem', text: (reason as Error).message })
    }
  }

  const showKind = (local: boolean) => {
    const options = providers.filter((p) => p.local === local)
    choose(options.find((p) => p.id === current.provider) ?? options.find((p) => running[p.id]) ?? options[0])
  }

  return (
    <dialog ref={dialog} className="dialog settings" onClose={onClose} aria-labelledby="settings-title">
      <form onSubmit={save}>
        <header>
          <h2 id="settings-title">Choose a model</h2>
          <button type="button" className="icon-button" onClick={() => dialog.current?.close()} aria-label="Close" title="Close"><Icon name="close" /></button>
        </header>
        <div className="settings-grid">
          <div className="providers">
            <div className="segments" ref={kinds}>
              {([true, false] as const).map((local) => (
                <label key={String(local)}>
                  <input type="radio" name="kind" checked={provider.local === local} onChange={() => showKind(local)} />
                  <Icon name={local ? 'chip' : 'key'} size={16} /> {local ? 'This computer' : 'API key'}
                </label>
              ))}
            </div>
            <div className="provider-list" role="radiogroup" aria-label="Provider" ref={list} key={String(provider.local)}>
              {providers.filter((p) => p.local === provider.local).map((p, i) => (
                <label key={p.id} className="provider" style={{ '--i': i } as React.CSSProperties}>
                  <input type="radio" name="provider" checked={p.id === form.provider} onChange={() => choose(p)} />
                  <span className="monogram" aria-hidden="true">{p.label[0]}</span>
                  <span>{p.label}</span>
                  {running[p.id] && <span className="running">Running</span>}
                </label>
              ))}
            </div>
          </div>
          <div className="settings-form" key={provider.id}>
            <p>{provider.setup}</p>
            <p className="privacy">
              {provider.local && /\/\/(localhost|127\.0\.0\.1|\[::1\])[:/]/.test(form.baseUrl + '/')
                ? 'Your code stays on this computer.'
                : `Each question sends the conflict and the code around it to ${hostOf(form.baseUrl) || provider.label}.`}
            </p>
            {provider.id !== 'gemini' && (
              <label className="field">
                <span>Server address</span>
                <input type="url" required value={form.baseUrl} onChange={(e) => change({ baseUrl: e.target.value })} />
              </label>
            )}
            {(provider.needsKey || provider.id === 'custom') && (
              <>
                <label className="field">
                  <span>API key {provider.id === 'custom' && '(optional)'}</span>
                  <input
                    type="password"
                    autoComplete="off"
                    placeholder={savedKey ? 'A key is saved. Type to replace it.' : ''}
                    value={form.apiKey}
                    onChange={(e) => change({ apiKey: e.target.value })}
                  />
                </label>
                {provider.keyUrl && <a href={provider.keyUrl} target="_blank" rel="noreferrer">Get a key from {provider.label}</a>}
                <label className="check">
                  <input type="checkbox" checked={form.rememberKey} onChange={(e) => change({ rememberKey: e.target.checked })} />
                  <span>Remember the key. It is stored unencrypted in a file only your account can read.</span>
                </label>
              </>
            )}
            <label className="field">
              <span>Model</span>
              <input list="models" required value={form.model} onChange={(e) => change({ model: e.target.value })} placeholder="Type or pick a model" />
            </label>
            <datalist id="models">{models.map((m) => <option key={m} value={m} />)}</datalist>
            <p className="quiet">{modelNote}</p>
            <label className="field field-short">
              <span>Wait at most (seconds)</span>
              <input type="number" min={5} max={1800} value={form.timeoutSeconds} onChange={(e) => change({ timeoutSeconds: Number(e.target.value) })} />
            </label>
            {status && (
              <p key={status.kind} className={`status status-${status.kind}`} role="status">
                {status.kind === 'busy' ? <span className="thinking" aria-hidden="true"><span /><span /><span /></span> : <Icon name={status.kind === 'ok' ? 'check' : 'alert'} />}
                <span>{status.text}</span>
              </p>
            )}
          </div>
        </div>
        <footer>
          <button type="button" onClick={() => void test()} disabled={status?.kind === 'busy' || !form.model}><Icon name="play" /> Test</button>
          <button type="submit" className="primary"><Icon name="check" /> Save</button>
        </footer>
      </form>
    </dialog>
  )
}

function hostOf(address: string): string {
  try {
    return new URL(address).host
  } catch {
    return ''
  }
}
