export type Token = { text: string; kind: '' | 'comment' | 'string' | 'number' | 'keyword' }

const KEYWORDS = new Set(
  ('abstract as async await bool boolean break case catch char class const continue def default defer del delete do double elif else end enum ' +
    'except export extends extern false final finally float fn for from func function go if impl implements import in int interface is let lambda ' +
    'long match mod module mut namespace new nil none None not null or and package pass private protected pub public raise range return self ' +
    'static string struct super switch this throw throws trait true True False try type typeof undefined union unsafe use using val var void when where while with yield')
    .split(' '),
)

const HASH_COMMENTS = new Set(['python', 'ruby', 'bash', 'yaml', 'toml', 'dockerfile', 'php'])

const SLASH = /(\/\/.*|\/\*.*?(?:\*\/|$))|("(?:\\.|[^"\\])*"?|'(?:\\.|[^'\\])*'?|`(?:\\.|[^`\\])*`?)|(\b\d[\w.]*)|([A-Za-z_$][\w$]*)/g
const HASH = /(#.*)|("(?:\\.|[^"\\])*"?|'(?:\\.|[^'\\])*'?)|(\b\d[\w.]*)|([A-Za-z_$][\w$]*)/g

/** A single-line tokenizer: good enough for short snippets, and it never blocks on long ones. */
export function highlight(line: string, language: string): Token[] {
  if (!language || line.length > 400) return [{ text: line, kind: '' }]
  const tokens: Token[] = []
  let last = 0
  for (const match of line.matchAll(HASH_COMMENTS.has(language) ? HASH : SLASH)) {
    const kind = match[1] ? 'comment' : match[2] ? 'string' : match[3] ? 'number' : KEYWORDS.has(match[4]) ? 'keyword' : ''
    if (!kind) continue
    if (match.index > last) tokens.push({ text: line.slice(last, match.index), kind: '' })
    tokens.push({ text: match[0], kind })
    last = match.index + match[0].length
  }
  if (last < line.length || tokens.length === 0) tokens.push({ text: line.slice(last), kind: '' })
  return tokens
}
