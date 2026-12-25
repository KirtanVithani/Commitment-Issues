// Package resolutions defines the Phase 3 resolution data model: a patch proposal linked to a single
// run-scoped suggestion, plus the immutable audit events for its lifecycle.
package resolutions

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

const (
	StatusProposed         = "proposed"
	StatusPreviewed        = "previewed"
	StatusApproved         = "approved"
	StatusApplied          = "applied"
	StatusReverted         = "reverted"
	StatusStale            = "stale"
	StatusFailed           = "failed"
	StatusValidationFailed = "validation_failed"
	// StatusManualReview marks a resolution requiring manual review because the conflict region cannot be
	// safely mapped or language is unsupported.
	StatusManualReview = "manual_review"
)

const (
	// ApprovalNone marks a resolution that was never approved.
	ApprovalNone     = "none"
	ApprovalApproved = "approved"
	ApprovalExpired  = "expired"
)

const (
	ValidationNotRun    = "not_run"
	ValidationRunning   = "running"
	ValidationPassed    = "passed"
	ValidationFailed    = "failed"
	ValidationTimedOut  = "timed_out"
	ValidationCancelled = "cancelled"
)

const (
	EventProposed     = "proposed"
	EventPreviewed    = "previewed"
	EventApproved     = "approved"
	EventApplyStarted = "apply_started"
	// EventApplied records a successful atomic apply.
	EventApplied           = "applied"
	EventValidationStarted = "validation_started"
	EventValidationPassed  = "validation_passed"
	EventValidationFailed  = "validation_failed"
	EventRevertStarted     = "revert_started"
	EventReverted          = "reverted"
	EventStale             = "stale"
	EventFailed            = "failed"
)

const (
	ActorUser   = "user"
	ActorCLI    = "cli"
	ActorSystem = "system"
)

// ErrorCode is a stable, machine-readable identifier for a resolution failure.
type ErrorCode string

const (
	CodeResolutionNotFound ErrorCode = "RESOLUTION_NOT_FOUND"
	// CodeNotApproved indicates a mutation was attempted without explicit approval.
	CodeNotApproved    ErrorCode = "NOT_APPROVED"
	CodeAlreadyApplied ErrorCode = "ALREADY_APPLIED"
	CodeStaleFile      ErrorCode = "STALE_FILE"
	CodeInvalidPatch   ErrorCode = "INVALID_PATCH"
	// CodePathEscape indicates the target path leaves the repository root (including Windows drive/path
	// escapes).
	CodePathEscape         ErrorCode = "PATH_ESCAPE"
	CodeRepositoryMismatch ErrorCode = "REPOSITORY_MISMATCH"
	CodeApprovalExpired    ErrorCode = "APPROVAL_EXPIRED"
	CodeValidationFailure  ErrorCode = "VALIDATION_FAILURE"
	CodeRollbackFailure    ErrorCode = "ROLLBACK_FAILURE"
	CodeApplyInProgress    ErrorCode = "APPLY_IN_PROGRESS"
	CodeInvalidTransition  ErrorCode = "INVALID_TRANSITION"
)

// Resolution is one patch proposal linked to a single run-scoped suggestion.
type Resolution struct {
	ID                   string        `json:"id"`
	SuggestionID         string        `json:"suggestionId"`
	RunID                string        `json:"runId"`
	Repository           string        `json:"repository"`
	File                 string        `json:"file"`
	CollisionKey         string        `json:"collisionKey,omitempty"`
	Revision             int           `json:"revision,omitempty"`
	RegionID             string        `json:"regionId,omitempty"`
	StartLine            int           `json:"startLine,omitempty"`
	EndLine              int           `json:"endLine,omitempty"`
	StartOffset          int64         `json:"startOffset,omitempty"`
	EndOffset            int64         `json:"endOffset,omitempty"`
	ContentHash          string        `json:"contentHash,omitempty"`
	OriginalContentHash  string        `json:"originalContentHash,omitempty"`
	ContextHash          string        `json:"contextHash,omitempty"`
	Base                 string        `json:"base,omitempty"`
	Ours                 string        `json:"ours,omitempty"`
	Theirs               string        `json:"theirs,omitempty"`
	Replacement          string        `json:"replacement,omitempty"`
	Exact                bool          `json:"exact,omitempty"`
	Source               string        `json:"source,omitempty"`
	PreviewDiff          string        `json:"previewDiff,omitempty"`
	PreApplyContent      string        `json:"preApplyContent,omitempty"`
	PostApplyHash        string        `json:"postApplyHash,omitempty"`
	PostApplyContentHash string        `json:"postApplyContentHash,omitempty"`
	Status               string        `json:"status"`
	ApprovalStatus       string        `json:"approvalStatus,omitempty"`
	ValidationStatus     string        `json:"validationStatus,omitempty"`
	ValidationOutput     string        `json:"validationOutput,omitempty"`
	ValidationExitCode   int           `json:"validationExitCode,omitempty"`
	ValidationDuration   time.Duration `json:"validationDuration,omitempty"`
	// ApprovedAt, AppliedAt and RevertedAt bound the explicit mutation timestamps (UTC, zero when not yet
	// reached).
	ApprovedAt time.Time `json:"approvedAt,omitempty"`
	AppliedAt  time.Time `json:"appliedAt,omitempty"`
	RevertedAt time.Time `json:"revertedAt,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	// ErrorCode and ErrorMessage carry the typed, redacted failure information of the last failed operation.
	ErrorCode    string `json:"errorCode,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`
}

// ResolutionEvent is one immutable audit record.
type ResolutionEvent struct {
	Sequence     int64  `json:"sequence"`
	ResolutionID string `json:"resolutionId"`
	// RunID, Repository and File qualify the event so events from identical paths in different repositories
	// never collide.
	RunID          string    `json:"runId"`
	Repository     string    `json:"repository"`
	File           string    `json:"file"`
	Timestamp      time.Time `json:"timestamp"`
	Actor          string    `json:"actor"`
	Type           string    `json:"type"`
	PreviousStatus string    `json:"previousStatus,omitempty"`
	NewStatus      string    `json:"newStatus"`
	ErrorCode      string    `json:"errorCode,omitempty"`
}

// NewID returns a new opaque, URL-safe resolution identifier (32 lowercase hex characters).
func NewID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("res%016x", time.Now().UTC().UnixNano())
	}
	return hex.EncodeToString(buf)
}

// ValidateTransition checks if transitioning from fromStatus to toStatus is valid.
func ValidateTransition(fromStatus, toStatus string) error {
	if fromStatus == toStatus {
		return nil
	}
	transitions := map[string]map[string]bool{
		StatusProposed: {
			StatusPreviewed:    true,
			StatusApproved:     true,
			StatusStale:        true,
			StatusFailed:       true,
			StatusManualReview: true,
		},
		StatusPreviewed: {
			StatusApproved:     true,
			StatusStale:        true,
			StatusFailed:       true,
			StatusManualReview: true,
		},
		StatusApproved: {
			StatusPreviewed: true,
			StatusApplied:   true,
			StatusStale:     true,
			StatusFailed:    true,
		},
		StatusApplied: {
			StatusValidationFailed: true,
			StatusReverted:         true,
			StatusFailed:           true,
		},
		StatusValidationFailed: {
			StatusReverted: true,
			StatusFailed:   true,
		},
		StatusManualReview: {
			StatusStale:  true,
			StatusFailed: true,
		},
	}
	allowed, ok := transitions[fromStatus]
	if !ok || !allowed[toStatus] {
		return fmt.Errorf("invalid lifecycle transition from %s to %s", fromStatus, toStatus)
	}
	return nil
}
