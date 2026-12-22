package requests

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

const (
	// MaxCommentBodyRunes matches chk_request_comments_body in PostgreSQL.
	MaxCommentBodyRunes = 4000
)

// Comment-specific sentinel domain errors mapped cleanly by HTTP handlers.
var (
	ErrCommentNotFound  = errors.New("comment not found")
	ErrNotCommentAuthor = errors.New("only the comment author can delete this comment")
)

// RequestComment represents a chronological per-request clarification comment
// enriched with read-only Google profile attribution and effective project role.
type RequestComment struct {
	ID              uuid.UUID
	RequestID       uuid.UUID
	ProjectID       uuid.UUID
	AuthorID        uuid.UUID
	AuthorName      string
	AuthorAvatarURL string
	AuthorRole      string
	Body            string
	DeletedAt       *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// CreateCommentResult bundles a newly created comment with the parent request's
// authoritative active comment count and updated timestamp for board sync.
type CreateCommentResult struct {
	Comment          RequestComment
	CommentCount     int
	RequestUpdatedAt time.Time
}

// DeleteCommentResult reports the soft-deleted comment ID alongside the parent
// request's updated active comment count and timestamp for board sync.
type DeleteCommentResult struct {
	DeletedCommentID uuid.UUID
	CommentCount     int
	RequestUpdatedAt time.Time
}

// RequestCommentDTO is the client-safe JSON wire representation of a
// per-request comment, exposing viewer-scoped can_delete permissions.
type RequestCommentDTO struct {
	ID              string    `json:"id"`
	RequestID       string    `json:"request_id"`
	ProjectID       string    `json:"project_id"`
	AuthorID        string    `json:"author_id"`
	AuthorName      string    `json:"author_name"`
	AuthorAvatarURL string    `json:"author_avatar_url"`
	AuthorRole      string    `json:"author_role"`
	Body            string    `json:"body"`
	CanDelete       bool      `json:"can_delete"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// ToDTO converts a RequestComment into its viewer-scoped JSON representation.
// CanDelete is true strictly when the project is active, the comment is not
// soft-deleted, and viewerID matches the comment's original author.
func (c RequestComment) ToDTO(viewerID uuid.UUID, projectArchived bool) RequestCommentDTO {
	canDelete := !projectArchived &&
		c.DeletedAt == nil &&
		c.AuthorID == viewerID

	return RequestCommentDTO{
		ID:              c.ID.String(),
		RequestID:       c.RequestID.String(),
		ProjectID:       c.ProjectID.String(),
		AuthorID:        c.AuthorID.String(),
		AuthorName:      c.AuthorName,
		AuthorAvatarURL: c.AuthorAvatarURL,
		AuthorRole:      c.AuthorRole,
		Body:            c.Body,
		CanDelete:       canDelete,
		CreatedAt:       c.CreatedAt.UTC(),
		UpdatedAt:       c.UpdatedAt.UTC(),
	}
}
