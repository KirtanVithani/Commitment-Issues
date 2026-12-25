import { useEffect, useState } from 'react'
import { api, type Activity as ActivityData, type Source } from '../api'
import { Icon, type IconName } from '../ui/icons'
import { Empty } from '../ui/Strands'

const SOURCES: Record<Source, { text: string; icon: IconName }> = {
  ours: { text: 'Kept ours', icon: 'branch' },
  theirs: { text: 'Kept theirs', icon: 'branch' },
  both: { text: 'Kept both', icon: 'both' },
  manual: { text: 'Edited by hand', icon: 'pencil' },
  ai: { text: 'Used the model’s answer', icon: 'spark' },
  base: { text: 'Went back to the original', icon: 'undo' },
}
const time = (value: string) => new Date(value).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
const index = (i: number) => ({ '--i': Math.min(i, 14) }) as React.CSSProperties

export function Activity({ revision }: { revision: number }) {
  const [data, setData] = useState<ActivityData | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    api.activity().then(setData, (reason: Error) => setError(reason.message))
  }, [revision])
  if (error) return <p className="notice problem" role="alert"><Icon name="alert" /> <span>{error}</span></p>
  if (!data) return <Empty state="loading" title="Loading activity"><p>Reading the history of this session</p></Empty>

  const runs = data.runs.map((run) => ({ ...run, millis: Math.max(1, Date.parse(run.completedAt) - Date.parse(run.startedAt)) }))
  const slowest = Math.max(1, ...runs.map((r) => r.millis))
  return (
    <div className="activity view">
      <section>
        <h2>Changes written to files</h2>
        {data.changes.length === 0 ? (
          <p className="quiet">Nothing has been written yet. Settled conflicts appear here.</p>
        ) : (
          <ol className="timeline">
            {data.changes.map((change, i) => {
              const undone = change.status === 'reverted'
              const source = SOURCES[change.source]
              return (
                <li key={change.id} style={index(i)} className={undone ? 'undone' : `by-${change.source}`}>
                  <span className="timeline-mark"><Icon name={undone ? 'undo' : source.icon} size={16} /></span>
                  <div>
                    <b>{undone ? `${source.text}, then undone` : source.text}</b>
                    <span className="path">{change.file}, line {change.line}</span>
                  </div>
                  <time dateTime={change.at}>{time(change.at)}</time>
                </li>
              )
            })}
          </ol>
        )}
      </section>
      <section>
        <h2>Scans</h2>
        <table>
          <thead><tr><th>Time</th><th>Files read</th><th>Failed</th><th>Changed on both sides</th><th className="took">Took</th></tr></thead>
          <tbody>
            {runs.map((run, i) => (
              <tr key={run.runId + run.startedAt} style={index(i)}>
                <td>{time(run.startedAt)}</td>
                <td>{run.filesAnalyzed}</td>
                <td>{run.failedFiles ?? 0}</td>
                <td>{run.collisionCount}</td>
                <td className="took"><span className="took-bar"><span style={{ width: `${(run.millis / slowest) * 100}%` }} /></span> {run.millis.toLocaleString()} ms</td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>
    </div>
  )
}
