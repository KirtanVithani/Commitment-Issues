export type NodeType = 'conflict' | 'resolved' | 'overlap' | 'ours' | 'theirs'
export type Side = 'ours' | 'theirs'
export type Source = Side | 'both' | 'base' | 'manual' | 'ai'

export interface MapNode {
  id: string
  type: NodeType
  name: string
  kind: string
  scope?: string
  line: number
  change?: string
  region?: string
  resolution?: string
  source?: Source | ''
}

export interface MapFile {
  path: string
  repo: string
  language: string
  kind: string
  staged: boolean
  lines: number
  conflicts: number
  resolved: number
  overlaps: number
  ours: number
  theirs: number
  nodes: MapNode[]
}

export interface MergeMap {
  files: MapFile[]
  links: { from: string; to: string }[]
}

export interface Repository {
  name: string
  currentBranch: string
  incomingBranch: string
  path?: string
}

export interface MapResponse {
  revision: number
  repository: Repository
  data: MergeMap
}

export interface NodeDetail {
  file: string
  repo: string
  name: string
  region?: string
  line: number
  endLine?: number
  oursLabel?: string
  theirsLabel?: string
  base: string
  ours: string
  theirs: string
  result?: string
  hasBase: boolean
  before?: string[]
  after?: string[]
  contentHash?: string
  canUndo?: boolean
}

export interface Progress {
  state: 'idle' | 'scanning' | 'analyzing' | 'ready' | 'failed'
  done: number
  total: number
  millis: number
  message?: string
  revision: number
}

export interface Suggestion {
  code: string
  explanation: string
  score: number
  findings?: { check: string; details?: string }[]
  provider: string
  model: string
  millis: number
}

export interface Provider {
  id: string
  label: string
  local: boolean
  needsKey: boolean
  baseUrl: string
  defaultModel?: string
  keyUrl?: string
  setup: string
}

export interface AISettings {
  provider: string
  model: string
  baseUrl: string
  hasKey: boolean
  rememberKey: boolean
  timeoutSeconds: number
}

export interface AIUpdate {
  provider: string
  model: string
  baseUrl: string
  apiKey: string
  removeKey?: boolean
  rememberKey: boolean
  timeoutSeconds: number
}

export interface Usage {
  file: string
  line: number
  text: string
}

export interface CompareResult {
  base: string
  unrelated: boolean
  exact: boolean
  files: { path: string; status: string; explanation: string; conflicts: boolean }[]
  map: MergeMap
}

export interface Activity {
  changes: { id: string; file: string; line: number; source: Source; status: string; at: string }[]
  runs: { runId: string; startedAt: string; completedAt: string; filesAnalyzed: number; failedFiles?: number; collisionCount: number }[]
}

/** Git keeps no branch name for a rebase or cherry-pick. */
export const branchName = (name: string) => (name === 'unknown' || name === '' ? 'Incoming changes' : name)

export class ApiError extends Error {
  constructor(
    message: string,
    readonly code: string,
    readonly status: number,
  ) {
    super(message)
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  let response: Response
  try {
    response = await fetch(path, init)
  } catch (error) {
    if (error instanceof DOMException && error.name === 'AbortError') throw error
    throw new ApiError('The local server is not responding. Check that `ci serve` is still running.', 'OFFLINE', 0)
  }
  if (response.status === 204) return undefined as T
  const body = await response.json().catch(() => null)
  if (!response.ok || !body || body.success === false) {
    const message: string = body?.error?.message ?? `The server answered with status ${response.status}.`
    throw new ApiError(message.replace(/^[A-Z_]+: /, ''), body?.error?.code ?? '', response.status)
  }
  return body
}

const get = <T>(path: string, signal?: AbortSignal) => request<{ data: T }>(path, { signal }).then((r) => r.data)

const post = <T>(path: string, body: unknown = {}, signal?: AbortSignal) =>
  request<{ data: T }>(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    signal,
  }).then((r) => r.data)

const at = (file: MapFile) => ({ repositoryRoot: file.repo, file: file.path })

export const api = {
  map: (since: number) => request<MapResponse | undefined>(`/api/map?since=${since}`),
  node: (file: MapFile, node: MapNode, view: 'live' | 'compare', signal: AbortSignal) =>
    get<NodeDetail>(
      '/api/node?' +
        new URLSearchParams({
          view,
          id: node.id,
          file: file.path,
          repo: file.repo,
          region: node.region ?? '',
          resolution: node.resolution ?? '',
        }),
      signal,
    ),
  usages: (repo: string, name: string, signal: AbortSignal) =>
    get<Usage[]>('/api/usages?' + new URLSearchParams({ repo, name }), signal),
  resolve: (file: MapFile, body: { region: string; contentHash: string; source: Source; content?: string }) =>
    post<{ resolutionId: string; remaining: number; syntaxWarning?: string; validationStatus?: string; validationOutput?: string }>(
      '/api/conflicts/resolve',
      { ...at(file), ...body },
    ),
  undo: (file: MapFile, resolutionId: string) => post('/api/conflicts/undo', { ...at(file), resolutionId }),
  suggest: (file: MapFile, region: string, signal: AbortSignal) =>
    post<Suggestion>('/api/conflicts/suggest', { ...at(file), region }, signal),
  prompt: (file: MapFile, region: string) =>
    post<{ prompt: string; tokens: number }>('/api/conflicts/suggest', { ...at(file), region, preview: true }),
  stage: (file: MapFile) => post('/api/files/stage', at(file)),
  choose: (file: MapFile, side: Side) => post('/api/files/choose', { ...at(file), side }),
  rescan: () => post('/api/analysis/refresh', {}),
  refs: () => get<{ name: string; type: string }[]>('/api/git/branches'),
  compare: (oursRef: string, theirsRef: string) => post<CompareResult>('/api/compare/map', { oursRef, theirsRef }),
  activity: () => get<Activity>('/api/activity'),
  ai: () => get<{ current: AISettings; providers: Provider[] }>('/api/ai'),
  saveAI: (update: AIUpdate) => post<AISettings>('/api/ai', update),
  models: (update: AIUpdate, signal: AbortSignal) => post<string[] | null>('/api/ai/models', update, signal),
  testAI: (update: AIUpdate) => post<{ millis: number; code: string }>('/api/ai/test', update),
  detectAI: () => post<{ id: string; models: string[] | null }[]>('/api/ai/detect'),
}
