import { memo, useMemo, useState } from 'react'
import { markChanges, type Line } from './diff'
import { highlight } from './highlight'

const PAGE = 400

interface Props {
  text: string
  /** When given, lines that are not in this version are marked. */
  against?: string
  language: string
  tone?: 'ours' | 'theirs' | 'plain'
  empty?: string
}

export const Code = memo(function Code({ text, against, language, tone = 'plain', empty = 'Nothing on this side.' }: Props) {
  const [limit, setLimit] = useState(PAGE)
  const lines = useMemo<Line[]>(
    () => (against === undefined ? text.split('\n').map((line) => ({ text: line, changed: false })) : markChanges(against, text)),
    [text, against],
  )
  if (text === '') return <p className="code-empty">{empty}</p>
  return (
    <div className={`code code-${tone}`} tabIndex={0}>
      <pre>
        {lines.slice(0, limit).map((line, i) => (
          <CodeLine key={i} index={i} line={line} language={language} />
        ))}
      </pre>
      {lines.length > limit && (
        <button type="button" className="link" onClick={() => setLimit(limit * 4)}>
          Show more of {lines.length} lines
        </button>
      )}
    </div>
  )
})

function CodeLine({ line, index, language }: { line: Line; index: number; language: string }) {
  return (
    <span className={line.changed ? 'code-line changed' : 'code-line'} style={line.changed && index < 20 ? ({ '--i': index } as React.CSSProperties) : undefined}>
      {highlight(line.text, language).map((token, i) => (token.kind ? <i key={i} className={`t-${token.kind}`}>{token.text}</i> : token.text))}
      {'\n'}
    </span>
  )
}
