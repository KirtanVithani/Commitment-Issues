import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import Suggestions from './suggestions'

const mockSuggestions = [
  {
    id: 'sug-1',
    file: 'src/calc.js',
    provider: 'ollama',
    model: 'codellama',
    repository: 'my-repo',
    collisionKey: 'calculate-Function',
    collision: {
      name: 'calculate',
      kind: 'Function',
      line: 42,
    },
    resolutionId: 'res-1',
    status: 'proposed',
    resolution: {
      confidence_score: 88,
      explanation: 'Unified both addition and multiplication logic',
      resolved_code: 'function calculate(x) { return x * 2 + 1; }',
      conflict_type: 'Function',
    },
  },
]

const mockResolution = {
  resolutionId: 'res-1',
  status: 'proposed',
  approvalStatus: 'none',
  validationStatus: 'passed',
}

beforeEach(() => {
  globalThis.fetch = vi.fn((url) => {
    const urlStr = String(url)
    if (urlStr.includes('/api/suggestions')) {
      return Promise.resolve({
        ok: true,
        json: async () => ({ success: true, data: mockSuggestions, meta: { total: 1, failed: 0 } }),
      })
    }
    if (urlStr.includes('/api/resolutions/res-1/approve')) {
      return Promise.resolve({
        ok: true,
        json: async () => ({
          success: true,
          data: { ...mockResolution, approvalStatus: 'approved' },
        }),
      })
    }
    if (urlStr.includes('/api/resolutions/res-1')) {
      return Promise.resolve({
        ok: true,
        json: async () => ({ success: true, data: mockResolution }),
      })
    }
    return Promise.resolve({ ok: true, json: async () => ({ success: true, data: {} }) })
  })
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('Suggestions Tab', () => {
  it('renders suggestion details and deterministic verification badge', async () => {
    render(
      <MemoryRouter>
        <Suggestions />
      </MemoryRouter>
    )

    await waitFor(() => expect(screen.getByText('src/calc.js')).toBeInTheDocument())
    expect(screen.getByText(/calculate · Line 42/i)).toBeInTheDocument()

    // Check deterministic verification badge
    expect(screen.getByText('Syntax Checked')).toBeInTheDocument()
    expect(screen.getByText(/Unified both addition and multiplication/i)).toBeInTheDocument()
  })

  it('allows approving a suggested resolution', async () => {
    render(
      <MemoryRouter>
        <Suggestions />
      </MemoryRouter>
    )

    await waitFor(() => expect(screen.getByRole('button', { name: /Approve/i })).toBeInTheDocument())
    const approveBtn = screen.getByRole('button', { name: /Approve/i })
    fireEvent.click(approveBtn)

    await waitFor(() => {
      expect(globalThis.fetch).toHaveBeenCalledWith(
        expect.stringContaining('/api/resolutions/res-1/approve'),
        expect.objectContaining({ method: 'POST' })
      )
    })
  })

  it('displays provider unavailable error when code is PROVIDER_UNAVAILABLE', async () => {
    globalThis.fetch = vi.fn().mockResolvedValue({
      ok: false,
      status: 503,
      json: async () => ({
        success: false,
        error: { code: 'PROVIDER_UNAVAILABLE', message: 'Ollama is unreachable at localhost:11434' },
      }),
    })

    render(
      <MemoryRouter>
        <Suggestions />
      </MemoryRouter>
    )

    await waitFor(() => {
      expect(screen.getByText('AI Provider Unavailable')).toBeInTheDocument()
      expect(screen.getByText(/Ollama is unreachable/i)).toBeInTheDocument()
    })
  })

  it('renders deterministic verification score and findings checklist when provided', async () => {
    const verifiedSuggestion = [
      {
        ...mockSuggestions[0],
        id: 'sug-2',
        verification: {
          score: 65,
          status: 'needs_review',
          findings: [
            { check: 'markers', weight: 15, details: 'proposed content still contains conflict markers' },
            { check: 'preservation', weight: 20, details: 'lost essential imports' },
          ],
        },
      },
    ]

    globalThis.fetch = vi.fn((url) => {
      const urlStr = String(url)
      if (urlStr.includes('/api/suggestions')) {
        return Promise.resolve({
          ok: true,
          json: async () => ({ success: true, data: verifiedSuggestion, meta: { total: 1, failed: 0 } }),
        })
      }
      return Promise.resolve({ ok: true, json: async () => ({ success: true, data: {} }) })
    })

    render(
      <MemoryRouter>
        <Suggestions />
      </MemoryRouter>
    )

    await waitFor(() => expect(screen.getByText(/Verified: 65\/100/i)).toBeInTheDocument())
    expect(screen.getByText(/Deterministic Verification Findings/i)).toBeInTheDocument()
    expect(screen.getByText(/proposed content still contains conflict markers/i)).toBeInTheDocument()
    expect(screen.getByText(/lost essential imports/i)).toBeInTheDocument()
  })

  it('updates resolution and sibling appliedResolutionIds on Apply Patch', async () => {
    const twoSuggestions = [
      { ...mockSuggestions[0], id: 'sug-1', resolutionId: 'res-1' },
      {
        ...mockSuggestions[0],
        id: 'sug-2',
        collisionKey: 'helper-Function',
        collision: { name: 'helper', kind: 'Function', line: 50 },
        resolutionId: 'res-2',
      },
    ]
    const approvedOne = { id: 'res-1', status: 'approved', approvalStatus: 'approved', validationStatus: 'not_run' }
    const approvedTwo = { id: 'res-2', status: 'approved', approvalStatus: 'approved', validationStatus: 'not_run' }
    const appliedOne = { id: 'res-1', status: 'applied', approvalStatus: 'approved', validationStatus: 'passed' }

    globalThis.fetch = vi.fn((url) => {
      const urlStr = String(url)
      if (urlStr.includes('/api/suggestions')) {
        return Promise.resolve({
          ok: true,
          json: async () => ({ success: true, data: twoSuggestions, meta: { total: 2, failed: 0 } }),
        })
      }
      if (urlStr.endsWith('/api/resolutions')) {
        return Promise.resolve({
          ok: true,
          json: async () => ({ success: true, data: [approvedOne, approvedTwo] }),
        })
      }
      if (urlStr.includes('/api/resolutions/res-1/apply')) {
        return Promise.resolve({
          ok: true,
          json: async () => ({
            success: true,
            data: appliedOne,
            postApplyHash: 'abc123',
            appliedResolutionIds: ['res-1', 'res-2'],
          }),
        })
      }
      return Promise.resolve({ ok: true, json: async () => ({ success: true, data: {} }) })
    })

    render(
      <MemoryRouter>
        <Suggestions />
      </MemoryRouter>
    )

    const applyButtons = await screen.findAllByRole('button', { name: /Apply Patch/i })
    fireEvent.click(applyButtons[0])

    await waitFor(() => {
      expect(screen.getAllByRole('button', { name: /Revert Applied Patch/i })).toHaveLength(2)
    })
  })

  it('disables Preview Diff button when resolution is reverted', async () => {
    const revertedRes = { id: 'res-1', status: 'reverted', approvalStatus: 'approved', validationStatus: 'passed' }
    globalThis.fetch = vi.fn((url) => {
      const urlStr = String(url)
      if (urlStr.includes('/api/suggestions')) {
        return Promise.resolve({
          ok: true,
          json: async () => ({ success: true, data: mockSuggestions, meta: { total: 1, failed: 0 } }),
        })
      }
      if (urlStr.endsWith('/api/resolutions')) {
        return Promise.resolve({ ok: true, json: async () => ({ success: true, data: [revertedRes] }) })
      }
      return Promise.resolve({ ok: true, json: async () => ({ success: true, data: {} }) })
    })

    render(
      <MemoryRouter>
        <Suggestions />
      </MemoryRouter>
    )

    const previewBtn = await screen.findByRole('button', { name: /Preview Diff/i })
    expect(previewBtn).toBeDisabled()
  })

  it('keeps edited replacement code visible after Preview Edited Patch', async () => {
    const sugWithCode = [
      {
        ...mockSuggestions[0],
        resolution: {
          ...mockSuggestions[0].resolution,
          suggested_code: 'function calculate(x) { return x; }',
        },
      },
    ]
    const baseRes = { id: 'res-1', status: 'proposed', approvalStatus: 'none', replacement: 'function calculate(x) { return x; }' }
    globalThis.fetch = vi.fn((url) => {
      const urlStr = String(url)
      if (urlStr.includes('/api/suggestions')) {
        return Promise.resolve({
          ok: true,
          json: async () => ({ success: true, data: sugWithCode, meta: { total: 1, failed: 0 } }),
        })
      }
      if (urlStr.endsWith('/api/resolutions')) {
        return Promise.resolve({ ok: true, json: async () => ({ success: true, data: [baseRes] }) })
      }
      if (urlStr.includes('/api/resolutions/res-1/preview')) {
        return Promise.resolve({
          ok: true,
          json: async () => ({
            success: true,
            data: {
              ...baseRes,
              status: 'previewed',
              replacement: 'customMerged()',
              previewDiff: '@@ -1 +1 @@\n-old\n+customMerged()',
            },
            proposedContent: 'customMerged()',
          }),
        })
      }
      return Promise.resolve({ ok: true, json: async () => ({ success: true, data: {} }) })
    })

    const { container } = render(
      <MemoryRouter>
        <Suggestions />
      </MemoryRouter>
    )

    const editBtn = await screen.findByRole('button', { name: /Edit Before Approving/i })
    fireEvent.click(editBtn)
    const textarea = container.querySelector('textarea.resolution-edit-area')
    fireEvent.change(textarea, { target: { value: 'customMerged()' } })
    fireEvent.click(screen.getByRole('button', { name: /Preview Edited Patch/i }))

    await waitFor(() => {
      expect(container.querySelector('.ai-suggestion-block pre')?.textContent).toContain('customMerged()')
    })
  })

  it('renders friendly empty state instead of error panel for ANALYSIS_NOT_FOUND', async () => {
    globalThis.fetch = vi.fn().mockResolvedValue({
      ok: false,
      status: 404,
      json: async () => ({
        success: false,
        error: { code: 'ANALYSIS_NOT_FOUND', message: 'No analysis found' },
      }),
    })

    render(
      <MemoryRouter>
        <Suggestions />
      </MemoryRouter>
    )

    await waitFor(() => {
      expect(screen.getByText(/No conflict suggestions available/i)).toBeInTheDocument()
    })
    expect(screen.queryByText(/Error Loading Suggestions/i)).not.toBeInTheDocument()
  })

  it('does not trigger Apply on Enter when an interactive button has focus', async () => {
    render(
      <MemoryRouter>
        <Suggestions />
      </MemoryRouter>
    )

    const approveBtn = await screen.findByRole('button', { name: /Approve/i })
    approveBtn.focus()
    fireEvent.keyDown(approveBtn, { key: 'Enter', code: 'Enter' })

    expect(globalThis.fetch).not.toHaveBeenCalledWith(
      expect.stringContaining('/apply'),
      expect.anything()
    )
  })

  it('requires approval and a second Enter before applying from the keyboard', async () => {
    render(
      <MemoryRouter>
        <Suggestions />
      </MemoryRouter>
    )
    await screen.findByText('src/calc.js')

    // Enter on an unapproved resolution must not reach the apply endpoint.
    fireEvent.keyDown(document.body, { key: 'Enter', code: 'Enter' })
    expect(globalThis.fetch).not.toHaveBeenCalledWith(
      expect.stringContaining('/apply'),
      expect.anything()
    )

    fireEvent.keyDown(document.body, { key: 'a', code: 'KeyA' })
    await waitFor(() => expect(screen.getByText(/Explicitly Approved/i)).toBeInTheDocument())

    // First Enter only arms the confirmation; the patch is not written.
    fireEvent.keyDown(document.body, { key: 'Enter', code: 'Enter' })
    expect(globalThis.fetch).not.toHaveBeenCalledWith(
      expect.stringContaining('/apply'),
      expect.anything()
    )
    expect(await screen.findByText(/Press Enter again/i)).toBeInTheDocument()

    // Second Enter applies.
    fireEvent.keyDown(document.body, { key: 'Enter', code: 'Enter' })
    await waitFor(() =>
      expect(globalThis.fetch).toHaveBeenCalledWith(
        expect.stringContaining('/api/resolutions/res-1/apply'),
        expect.anything()
      )
    )
  })
})

