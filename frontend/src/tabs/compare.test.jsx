import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import Compare from './compare'

const baseResult = {
  repo1: '.',
  baseRef: 'abc123',
  oursRef: 'feature-a',
  theirsRef: 'feature-b',
  mergeBaseResolved: true,
  unrelatedRepositories: false,
  summary: {
    totalFiles: 1,
    oursOnly: 0,
    theirsOnly: 0,
    identical: 0,
    structuralCollisions: 1,
    contentConflicts: 0,
    addAddConflicts: 0,
    deleteModifyConflicts: 0,
    renameConflicts: 0,
    binaryConflicts: 0,
    unsupported: 0,
    errors: 0,
  },
  files: [
    {
      path: 'src/calc.js',
      status: 'structural_collision',
      explanation: '1 structural collision(s) detected: calculate (Function)',
      recommendation: 'Reconcile conflicting definitions',
      smartDiff: {
        collisions: [
          {
            type: 'COLLISION',
            kind: 'Function',
            name: 'calculate',
            line: 3,
            base_content: 'return x + 1',
            our_content: 'return x + 2',
            their_content: 'return x * 2',
          },
        ],
      },
    },
  ],
}

function mockFetch(payload, ok = true) {
  return vi.fn().mockImplementation((url) => {
    // The ref-autocomplete call fires on mount; return an empty ref list.
    if (typeof url === 'string' && url.includes('/api/git/branches')) {
      return Promise.resolve({ ok: true, status: 200, json: async () => ({ success: true, data: [] }) })
    }
    return Promise.resolve({
      ok,
      status: ok ? 200 : 400,
      json: async () => payload,
    })
  })
}

beforeEach(() => {
  globalThis.fetch = mockFetch({ success: true, data: baseResult })
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('Compare tab', () => {
  it('renders the ref inputs', () => {
    render(<Compare />)
    expect(screen.getByLabelText(/Ours/i)).toBeInTheDocument()
    expect(screen.getByLabelText(/Theirs/i)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Compare/i })).toBeInTheDocument()
  })

  it('rejects submission without both refs and never calls the compare API', () => {
    render(<Compare />)
    fireEvent.click(screen.getByRole('button', { name: /Compare/i }))
    const compareCalls = globalThis.fetch.mock.calls.filter(([url]) => String(url).includes('/api/compare'))
    expect(compareCalls.length).toBe(0)
    expect(screen.getByText(/required/i)).toBeInTheDocument()
  })

  it('posts the refs and renders the comparison result', async () => {
    render(<Compare />)
    fireEvent.change(screen.getByLabelText(/Ours/i), { target: { value: 'feature-a' } })
    fireEvent.change(screen.getByLabelText(/Theirs/i), { target: { value: 'feature-b' } })
    fireEvent.click(screen.getByRole('button', { name: /Compare/i }))

    await waitFor(() => {
      const compareCalls = globalThis.fetch.mock.calls.filter(([url]) => String(url).includes('/api/compare'))
      expect(compareCalls.length).toBe(1)
    })

    const compareCall = globalThis.fetch.mock.calls.find(([url]) => String(url).includes('/api/compare'))
    const [url, options] = compareCall
    expect(url).toContain('/api/compare')
    const body = JSON.parse(options.body)
    expect(body.oursRef).toBe('feature-a')
    expect(body.theirsRef).toBe('feature-b')

    await waitFor(() => expect(screen.getByText('src/calc.js')).toBeInTheDocument())
    expect(screen.getByText('Structural collision')).toBeInTheDocument()
    expect(screen.getAllByText(/calculate/).length).toBeGreaterThan(0)
    expect(screen.getByText('return x * 2')).toBeInTheDocument()
  })

  it('surfaces typed API errors', async () => {
    globalThis.fetch = mockFetch(
      { success: false, error: { code: 'COMPARE_REF_INVALID', message: 'bad ref' } },
      false,
    )
    render(<Compare />)
    fireEvent.change(screen.getByLabelText(/Ours/i), { target: { value: 'nope' } })
    fireEvent.change(screen.getByLabelText(/Theirs/i), { target: { value: 'nada' } })
    fireEvent.click(screen.getByRole('button', { name: /Compare/i }))

    await waitFor(() => expect(screen.getByText(/COMPARE_REF_INVALID/)).toBeInTheDocument())
  })

  it('initializes repositoryRoot from /api/repository before loading refs', async () => {
    globalThis.fetch = vi.fn(async (url) => {
      if (String(url).includes('/api/repository')) {
        return {
          ok: true,
          status: 200,
          json: async () => ({ success: true, data: { name: 'demo', path: '/workspace/demo' } }),
        }
      }
      if (String(url).includes('/api/git/branches')) {
        return {
          ok: true,
          status: 200,
          json: async () => ({ success: true, data: [{ name: 'main', kind: 'branch' }] }),
        }
      }
      return { ok: true, status: 200, json: async () => ({ success: true, data: baseResult }) }
    })

    render(<Compare />)

    await waitFor(() => {
      const branchCalls = globalThis.fetch.mock.calls.filter(([url]) => String(url).includes('/api/git/branches'))
      expect(branchCalls.some(([url]) => String(url).includes('repositoryRoot=%2Fworkspace%2Fdemo'))).toBe(true)
    })
    expect(screen.getByLabelText(/Repository/i).value).toBe('/workspace/demo')
  })
})
