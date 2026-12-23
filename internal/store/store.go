package store

import (
	"context"
	"errors"
	"time"

	"github.com/PoorDoomer/Rani/internal/domain"
)

var (
	ErrNotFound      = errors.New("not found")
	ErrThreadLocked  = errors.New("thread is locked")
	ErrAlreadyExists = errors.New("already exists")
	ErrBoardFull     = errors.New("board full")
)

// Store is the persistence boundary for the board service.
// Implementations: PostgresStore (production) and MemoryStore (local/tests).
type Store interface {
	Ping(ctx context.Context) error
	Close()

	// Boards
	ListBoards(ctx context.Context) ([]domain.Board, error)
	GetBoardBySlug(ctx context.Context, slug string) (*domain.Board, error)
	CreateBoard(ctx context.Context, b *domain.Board) error
	UpdateBoard(ctx context.Context, b *domain.Board) error

	// Media (content-addressed, deduplicated)
	UpsertMedia(ctx context.Context, m *domain.Media) (*domain.Media, error)
	GetMedia(ctx context.Context, hash string) (*domain.Media, error)
	ReleaseMedia(ctx context.Context, hash string) error

	// Threads & posts. Thread.ID == OP post number (per board).
	CreateThread(ctx context.Context, board *domain.Board, thread *domain.Thread, op *domain.Post) (archivedThreadIDs []int64, err error)
	CreateReply(ctx context.Context, board *domain.Board, post *domain.Post, bump bool) (*domain.Thread, error)
	GetThread(ctx context.Context, boardID int16, opNo int64) (*domain.Thread, []domain.Post, error)
	GetPost(ctx context.Context, boardID int16, postNo int64) (*domain.Post, error)
	ListThreadsPage(ctx context.Context, boardID int16, page, perPage int) ([]domain.Thread, int, error)
	ListCatalog(ctx context.Context, boardID int16) ([]domain.Thread, error)
	ListLatestThreads(ctx context.Context, limit int) ([]domain.Thread, error)
	DeletePost(ctx context.Context, boardID int16, postNo int64) (*domain.Post, error)
	DeletePostFile(ctx context.Context, boardID int16, postNo int64) (*domain.Post, error)
	SetThreadFlags(ctx context.Context, boardID int16, threadID int64, sticky, locked *bool) error
	ArchiveOldestThreads(ctx context.Context, boardID int16, keep int) ([]int64, error)
	PruneExpiredThreads(ctx context.Context, olderThan time.Time) ([]int64, error)
	IncrementThreadViews(ctx context.Context, boardID int16, threadID int64, delta int64) error
	GetStats(ctx context.Context) (domain.Stats, error)

	// Search (Darija/Arabic/Arabizi normalized)
	Search(ctx context.Context, boardSlug, query string, limit int) ([]domain.SearchResult, error)

	// Reports & moderation
	CreateReport(ctx context.Context, r *domain.Report) error
	ListReports(ctx context.Context, status string, limit int) ([]domain.Report, error)
	ResolveReport(ctx context.Context, id int64) error
	AddModLog(ctx context.Context, e *domain.ModLogEntry) error
	ListModLog(ctx context.Context, limit int) ([]domain.ModLogEntry, error)
	CreateBan(ctx context.Context, b *domain.Ban) error
	FindBan(ctx context.Context, tokenHash, boardSlug string, now time.Time) (*domain.Ban, error)

	// Isolated staff accounts & optional members
	CreateStaff(ctx context.Context, u *domain.StaffUser) error
	GetStaffByUsername(ctx context.Context, username string) (*domain.StaffUser, error)
	CountStaff(ctx context.Context) (int, error)
	GetMemberBySubject(ctx context.Context, subject string) (*domain.Member, error)
	UpsertMember(ctx context.Context, m *domain.Member) error
}
