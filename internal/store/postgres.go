package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PoorDoomer/Rani/internal/domain"
)

// PostgresStore is the production Store backed by PostgreSQL via pgx/v5.
type PostgresStore struct {
	pool *pgxpool.Pool
}

var _ Store = (*PostgresStore)(nil)

// NewPostgres connects to PostgreSQL and verifies the connection with a Ping.
func NewPostgres(ctx context.Context, dsn string) (*PostgresStore, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &PostgresStore{pool: pool}, nil
}

func (p *PostgresStore) Ping(ctx context.Context) error {
	return p.pool.Ping(ctx)
}

func (p *PostgresStore) Close() {
	if p != nil && p.pool != nil {
		p.pool.Close()
	}
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func isNoRows(err error) bool {
	return errors.Is(err, pgx.ErrNoRows)
}

// ---------------------------------------------------------------------------
// Boards
// ---------------------------------------------------------------------------

const boardCols = `b.id, b.slug, b.title_ar, b.description_ar, b.default_anon,
	b.enable_poster_id, b.bump_limit, b.max_active_threads, b.image_required_op,
	b.is_nsfw, b.next_post_no, b.created_at`

func scanBoard(row pgx.Row, withCounts bool) (*domain.Board, time.Time, error) {
	var b domain.Board
	var nextPostNo int64
	var createdAt time.Time
	dest := []any{
		&b.ID, &b.Slug, &b.TitleAr, &b.DescriptionAr, &b.DefaultAnon,
		&b.EnablePosterID, &b.BumpLimit, &b.MaxActiveThreads, &b.ImageRequiredOP,
		&b.IsNSFW, &nextPostNo, &createdAt,
	}
	if withCounts {
		dest = append(dest, &b.ActiveThreadCount, &b.PostCount)
	}
	if err := row.Scan(dest...); err != nil {
		return nil, time.Time{}, err
	}
	return &b, createdAt, nil
}

const boardCountsCols = `,
	(SELECT COUNT(*) FROM threads t WHERE t.board_id = b.id AND t.status = 'active')::int,
	(SELECT COUNT(*) FROM posts p WHERE p.board_id = b.id AND p.is_deleted = FALSE)`

func (p *PostgresStore) ListBoards(ctx context.Context) ([]domain.Board, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+boardCols+boardCountsCols+` FROM boards b ORDER BY b.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Board, 0)
	for rows.Next() {
		b, _, err := scanBoard(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

func (p *PostgresStore) GetBoardBySlug(ctx context.Context, slug string) (*domain.Board, error) {
	row := p.pool.QueryRow(ctx, `SELECT `+boardCols+boardCountsCols+` FROM boards b WHERE LOWER(b.slug) = LOWER($1)`, slug)
	b, _, err := scanBoard(row, true)
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	return b, err
}

func (p *PostgresStore) CreateBoard(ctx context.Context, b *domain.Board) error {
	if b.DefaultAnon == "" {
		b.DefaultAnon = "Charmol"
	}
	if b.BumpLimit <= 0 {
		b.BumpLimit = 300
	}
	if b.MaxActiveThreads <= 0 {
		b.MaxActiveThreads = 150
	}
	var createdAt time.Time
	err := p.pool.QueryRow(ctx, `
		INSERT INTO boards (slug, title_ar, description_ar, default_anon, enable_poster_id,
			bump_limit, max_active_threads, image_required_op, is_nsfw)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		RETURNING id, next_post_no, created_at`,
		b.Slug, b.TitleAr, b.DescriptionAr, b.DefaultAnon, b.EnablePosterID,
		b.BumpLimit, b.MaxActiveThreads, b.ImageRequiredOP, b.IsNSFW,
	).Scan(&b.ID, new(int64), &createdAt)
	if isUniqueViolation(err) {
		return ErrAlreadyExists
	}
	return err
}

func (p *PostgresStore) UpdateBoard(ctx context.Context, b *domain.Board) error {
	tag, err := p.pool.Exec(ctx, `
		UPDATE boards SET slug=$2, title_ar=$3, description_ar=$4, default_anon=$5,
			enable_poster_id=$6, bump_limit=$7, max_active_threads=$8,
			image_required_op=$9, is_nsfw=$10
		WHERE id=$1`,
		b.ID, b.Slug, b.TitleAr, b.DescriptionAr, b.DefaultAnon,
		b.EnablePosterID, b.BumpLimit, b.MaxActiveThreads, b.ImageRequiredOP, b.IsNSFW,
	)
	if isUniqueViolation(err) {
		return ErrAlreadyExists
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------------------
// Media
// ---------------------------------------------------------------------------

const mediaCols = `m.hash, m.mime_type, m.size_bytes, m.width, m.height, m.duration_ms,
	m.thumb_width, m.thumb_height, m.phash, m.ref_count, m.is_banned, m.created_at`

func scanMedia(row pgx.Row) (*domain.Media, error) {
	var m domain.Media
	err := row.Scan(&m.BLAKE3, &m.MimeType, &m.SizeBytes, &m.Width, &m.Height, &m.DurationMs,
		&m.ThumbWidth, &m.ThumbHeight, &m.PHash, &m.RefCount, &m.IsBanned, &m.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (p *PostgresStore) UpsertMedia(ctx context.Context, m *domain.Media) (*domain.Media, error) {
	row := p.pool.QueryRow(ctx, `
		INSERT INTO media_blobs (hash, mime_type, size_bytes, width, height, duration_ms,
			thumb_width, thumb_height, phash, ref_count, is_banned)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,1,FALSE)
		ON CONFLICT (hash) DO UPDATE SET ref_count = media_blobs.ref_count + 1
		RETURNING hash, mime_type, size_bytes, width, height, duration_ms,
			thumb_width, thumb_height, phash, ref_count, is_banned, created_at`,
		m.BLAKE3, m.MimeType, m.SizeBytes, m.Width, m.Height, m.DurationMs,
		m.ThumbWidth, m.ThumbHeight, m.PHash)
	out, err := scanMedia(row)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (p *PostgresStore) GetMedia(ctx context.Context, hash string) (*domain.Media, error) {
	row := p.pool.QueryRow(ctx, `SELECT `+mediaCols+` FROM media_blobs m WHERE m.hash = $1`, hash)
	m, err := scanMedia(row)
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	return m, err
}

func (p *PostgresStore) ReleaseMedia(ctx context.Context, hash string) error {
	if hash == "" {
		return nil
	}
	_, err := p.pool.Exec(ctx, `UPDATE media_blobs SET ref_count = GREATEST(ref_count - 1, 0) WHERE hash = $1`, hash)
	return err
}

// ---------------------------------------------------------------------------
// Shared post / thread scanning helpers
// ---------------------------------------------------------------------------

const postCols = `p.board_id, p.post_no, p.thread_id, p.is_op, p.author_name, p.tripcode,
	p.verified_handle, p.poster_id, p.body_raw, p.body_html, p.media_hash,
	p.original_filename, p.is_spoiler_img, p.delete_token_hash, p.ip_token_hash,
	p.ip_token_epoch, p.is_deleted, p.created_at`

const postMediaCols = `m.hash, m.mime_type, m.size_bytes, m.width, m.height, m.duration_ms,
	m.thumb_width, m.thumb_height, m.phash, m.ref_count, m.is_banned, m.created_at`

// postColsWithMedia expects the FROM clause to be `posts p LEFT JOIN media_blobs m ON m.hash = p.media_hash AND p.media_hash <> ”`.
const postColsWithMedia = postCols + `,
	COALESCE(m.hash, ''), COALESCE(m.mime_type, ''), COALESCE(m.size_bytes, 0),
	COALESCE(m.width, 0), COALESCE(m.height, 0), COALESCE(m.duration_ms, 0),
	COALESCE(m.thumb_width, 0), COALESCE(m.thumb_height, 0), COALESCE(m.phash, 0),
	COALESCE(m.ref_count, 0), COALESCE(m.is_banned, FALSE), m.created_at`

func scanPost(row pgx.Row) (*domain.Post, error) {
	var po domain.Post
	err := row.Scan(&po.BoardID, &po.PostNo, &po.ThreadID, &po.IsOP, &po.AuthorName, &po.Tripcode,
		&po.VerifiedHandle, &po.PosterID, &po.BodyRaw, &po.BodyHTML, &po.MediaHash,
		&po.OriginalFilename, &po.IsSpoilerImg, &po.DeleteTokenHash, &po.IPTokenHash,
		&po.IPTokenEpoch, &po.IsDeleted, &po.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &po, nil
}

func scanPostWithMedia(row pgx.Row) (*domain.Post, error) {
	var po domain.Post
	var mh, mmime string
	var msize, mw, mhgt, mdur, mtw, mth int
	var mphash int64
	var mref int
	var mbanned bool
	var mcreated *time.Time
	err := row.Scan(&po.BoardID, &po.PostNo, &po.ThreadID, &po.IsOP, &po.AuthorName, &po.Tripcode,
		&po.VerifiedHandle, &po.PosterID, &po.BodyRaw, &po.BodyHTML, &po.MediaHash,
		&po.OriginalFilename, &po.IsSpoilerImg, &po.DeleteTokenHash, &po.IPTokenHash,
		&po.IPTokenEpoch, &po.IsDeleted, &po.CreatedAt,
		&mh, &mmime, &msize, &mw, &mhgt, &mdur, &mtw, &mth, &mphash, &mref, &mbanned, &mcreated)
	if err != nil {
		return nil, err
	}
	if mh != "" && mcreated != nil {
		po.Media = &domain.Media{
			BLAKE3: mh, MimeType: mmime, SizeBytes: msize, Width: mw, Height: mhgt,
			DurationMs: mdur, ThumbWidth: mtw, ThumbHeight: mth, PHash: mphash,
			RefCount: mref, IsBanned: mbanned, CreatedAt: *mcreated,
		}
	}
	return &po, nil
}

const threadCols = `t.board_id, t.id, t.subject, t.status, t.is_sticky, t.is_locked,
	t.reply_count, t.image_count, t.view_count, t.bumped_at, t.created_at`

func scanThread(row pgx.Row) (*domain.Thread, error) {
	var t domain.Thread
	err := row.Scan(&t.BoardID, &t.ID, &t.Subject, &t.Status, &t.IsSticky, &t.IsLocked,
		&t.ReplyCount, &t.ImageCount, &t.ViewCount, &t.BumpedAt, &t.CreatedAt)
	if err != nil {
		return nil, err
	}
	t.OPPostNo = t.ID
	return &t, nil
}

const threadColsWithBoard = threadCols + `, b.slug, b.title_ar`

func scanThreadWithBoard(row pgx.Row) (*domain.Thread, error) {
	var t domain.Thread
	err := row.Scan(&t.BoardID, &t.ID, &t.Subject, &t.Status, &t.IsSticky, &t.IsLocked,
		&t.ReplyCount, &t.ImageCount, &t.ViewCount, &t.BumpedAt, &t.CreatedAt,
		&t.BoardSlug, &t.BoardTitle)
	if err != nil {
		return nil, err
	}
	t.OPPostNo = t.ID
	return &t, nil
}

const postFrom = `posts p LEFT JOIN media_blobs m ON m.hash = p.media_hash AND p.media_hash <> ''`

// ---------------------------------------------------------------------------
// Threads & posts
// ---------------------------------------------------------------------------

// nextPostNo assigns the next per-board post number inside tx.
func nextPostNo(ctx context.Context, tx pgx.Tx, boardID int16) (int64, error) {
	var no int64
	err := tx.QueryRow(ctx,
		`UPDATE boards SET next_post_no = next_post_no + 1 WHERE id = $1 RETURNING next_post_no - 1`,
		boardID,
	).Scan(&no)
	if isNoRows(err) {
		return 0, ErrNotFound
	}
	return no, err
}

// archiveOverflow marks non-sticky active threads beyond the newest maxActive as archived.
func (p *PostgresStore) archiveOverflow(ctx context.Context, boardID int16, maxActive int) ([]int64, error) {
	if maxActive <= 0 {
		return nil, nil
	}
	rows, err := p.pool.Query(ctx, `
		UPDATE threads SET status = 'archived'
		WHERE (board_id, id) IN (
			SELECT board_id, id FROM threads
			WHERE board_id = $1 AND status = 'active' AND is_sticky = FALSE
			ORDER BY bumped_at DESC, id DESC
			OFFSET $2
		)
		RETURNING id`, boardID, maxActive)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (p *PostgresStore) CreateThread(ctx context.Context, board *domain.Board, thread *domain.Thread, op *domain.Post) ([]int64, error) {
	if board == nil || thread == nil || op == nil {
		return nil, errors.New("board, thread and post are required")
	}
	now := time.Now().UTC()

	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var maxActive int
	err = tx.QueryRow(ctx, `SELECT max_active_threads FROM boards WHERE id = $1`, board.ID).Scan(&maxActive)
	if isNoRows(err) {
		if board.MaxActiveThreads > 0 {
			maxActive = board.MaxActiveThreads
		} else {
			return nil, ErrNotFound
		}
	} else if err != nil {
		return nil, err
	}

	postNo, err := nextPostNo(ctx, tx, board.ID)
	if err != nil {
		return nil, err
	}

	op.BoardID = board.ID
	op.PostNo = postNo
	op.ThreadID = postNo
	op.IsOP = true
	op.IsDeleted = false
	if op.AuthorName == "" {
		op.AuthorName = "Charmol"
	}
	if op.CreatedAt.IsZero() {
		op.CreatedAt = now
	} else {
		op.CreatedAt = op.CreatedAt.UTC()
	}

	thread.ID = postNo
	thread.OPPostNo = postNo
	thread.BoardID = board.ID
	thread.Status = "active"
	thread.OP = nil
	thread.LastReplies = nil
	if thread.BoardSlug == "" {
		thread.BoardSlug = board.Slug
	}
	if thread.BoardTitle == "" {
		thread.BoardTitle = board.TitleAr
	}
	if thread.CreatedAt.IsZero() {
		thread.CreatedAt = op.CreatedAt
	} else {
		thread.CreatedAt = thread.CreatedAt.UTC()
	}
	if thread.BumpedAt.IsZero() {
		thread.BumpedAt = thread.CreatedAt
	} else {
		thread.BumpedAt = thread.BumpedAt.UTC()
	}
	if op.MediaHash != "" && thread.ImageCount == 0 {
		thread.ImageCount = 1
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO threads (board_id, id, subject, status, is_sticky, is_locked,
			reply_count, image_count, view_count, bumped_at, created_at)
		VALUES ($1,$2,$3,'active',$4,$5,0,$6,0,$7,$8)`,
		thread.BoardID, thread.ID, thread.Subject, thread.IsSticky, thread.IsLocked,
		thread.ImageCount, thread.BumpedAt, thread.CreatedAt,
	)
	if err != nil {
		return nil, err
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO posts (board_id, post_no, thread_id, is_op, author_name, tripcode,
			verified_handle, poster_id, body_raw, body_html, media_hash, original_filename,
			is_spoiler_img, delete_token_hash, ip_token_hash, ip_token_epoch, is_deleted, created_at)
		VALUES ($1,$2,$3,TRUE,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,FALSE,$16)`,
		op.BoardID, op.PostNo, op.ThreadID, op.AuthorName, op.Tripcode, op.VerifiedHandle, op.PosterID,
		op.BodyRaw, op.BodyHTML, op.MediaHash, op.OriginalFilename, op.IsSpoilerImg,
		op.DeleteTokenHash, op.IPTokenHash, op.IPTokenEpoch, op.CreatedAt,
	)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	thread.OP = op
	archived, err := p.archiveOverflow(ctx, board.ID, maxActive)
	if err != nil {
		return nil, err
	}
	return archived, nil
}

func (p *PostgresStore) CreateReply(ctx context.Context, board *domain.Board, post *domain.Post, bump bool) (*domain.Thread, error) {
	if post == nil {
		return nil, errors.New("post is required")
	}
	boardID := post.BoardID
	if board != nil {
		boardID = board.ID
	}

	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var isLocked bool
	var status string
	err = tx.QueryRow(ctx,
		`SELECT is_locked, status FROM threads WHERE board_id = $1 AND id = $2 FOR UPDATE`,
		boardID, post.ThreadID,
	).Scan(&isLocked, &status)
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if isLocked {
		return nil, ErrThreadLocked
	}
	if status == "pruned" {
		return nil, ErrNotFound
	}

	var bumpLimit int
	err = tx.QueryRow(ctx, `SELECT bump_limit FROM boards WHERE id = $1`, boardID).Scan(&bumpLimit)
	if isNoRows(err) {
		if board != nil && board.BumpLimit > 0 {
			bumpLimit = board.BumpLimit
		} else {
			bumpLimit = 300
		}
	} else if err != nil {
		return nil, err
	}

	postNo, err := nextPostNo(ctx, tx, boardID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	post.BoardID = boardID
	post.PostNo = postNo
	post.IsOP = false
	post.IsDeleted = false
	if post.AuthorName == "" {
		post.AuthorName = "Charmol"
	}
	if post.CreatedAt.IsZero() {
		post.CreatedAt = now
	} else {
		post.CreatedAt = post.CreatedAt.UTC()
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO posts (board_id, post_no, thread_id, is_op, author_name, tripcode,
			verified_handle, poster_id, body_raw, body_html, media_hash, original_filename,
			is_spoiler_img, delete_token_hash, ip_token_hash, ip_token_epoch, is_deleted, created_at)
		VALUES ($1,$2,$3,FALSE,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,FALSE,$16)`,
		post.BoardID, post.PostNo, post.ThreadID, post.AuthorName, post.Tripcode, post.VerifiedHandle, post.PosterID,
		post.BodyRaw, post.BodyHTML, post.MediaHash, post.OriginalFilename, post.IsSpoilerImg,
		post.DeleteTokenHash, post.IPTokenHash, post.IPTokenEpoch, post.CreatedAt,
	)
	if err != nil {
		return nil, err
	}

	row := tx.QueryRow(ctx, `
		UPDATE threads t SET
			reply_count = t.reply_count + 1,
			image_count = t.image_count + CASE WHEN $3 <> '' THEN 1 ELSE 0 END,
			bumped_at = CASE WHEN $4 AND t.reply_count + 1 <= $5 THEN $6 ELSE t.bumped_at END
		WHERE t.board_id = $1 AND t.id = $2
		RETURNING `+threadCols,
		boardID, post.ThreadID, post.MediaHash, bump, bumpLimit, post.CreatedAt,
	)
	thread, err := scanThread(row)
	if err != nil {
		return nil, err
	}
	if board != nil {
		thread.BoardSlug = board.Slug
		thread.BoardTitle = board.TitleAr
	} else {
		var slug, title string
		if err := tx.QueryRow(ctx, `SELECT slug, title_ar FROM boards WHERE id = $1`, boardID).Scan(&slug, &title); err == nil {
			thread.BoardSlug, thread.BoardTitle = slug, title
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	if err := p.attachThread(ctx, thread); err != nil {
		return nil, err
	}
	return thread, nil
}

// attachThread populates t.OP and the last three non-deleted replies.
func (p *PostgresStore) attachThread(ctx context.Context, t *domain.Thread) error {
	opRow := p.pool.QueryRow(ctx, `SELECT `+postColsWithMedia+` FROM `+postFrom+`
		WHERE p.board_id = $1 AND p.thread_id = $2 AND p.post_no = $3 AND p.is_deleted = FALSE`,
		t.BoardID, t.ID, t.ID)
	op, err := scanPostWithMedia(opRow)
	if err != nil && !isNoRows(err) {
		return err
	}
	if err == nil {
		t.OP = op
	}

	rows, err := p.pool.Query(ctx, `SELECT `+postColsWithMedia+` FROM (
			SELECT * FROM posts
			WHERE board_id = $1 AND thread_id = $2 AND is_deleted = FALSE AND is_op = FALSE
			ORDER BY post_no DESC LIMIT 3
		) p LEFT JOIN media_blobs m ON m.hash = p.media_hash AND p.media_hash <> ''
		ORDER BY p.post_no ASC`, t.BoardID, t.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	replies := make([]domain.Post, 0)
	for rows.Next() {
		po, err := scanPostWithMedia(rows)
		if err != nil {
			return err
		}
		replies = append(replies, *po)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	t.LastReplies = replies
	return nil
}

func (p *PostgresStore) GetThread(ctx context.Context, boardID int16, opNo int64) (*domain.Thread, []domain.Post, error) {
	row := p.pool.QueryRow(ctx, `SELECT `+threadColsWithBoard+`
		FROM threads t JOIN boards b ON b.id = t.board_id
		WHERE t.board_id = $1 AND t.id = $2 AND t.status <> 'pruned'`, boardID, opNo)
	thread, err := scanThreadWithBoard(row)
	if isNoRows(err) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}

	rows, err := p.pool.Query(ctx, `SELECT `+postColsWithMedia+` FROM `+postFrom+`
		WHERE p.board_id = $1 AND p.thread_id = $2 AND p.is_deleted = FALSE
		ORDER BY p.post_no ASC`, boardID, opNo)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	posts := make([]domain.Post, 0)
	for rows.Next() {
		po, err := scanPostWithMedia(rows)
		if err != nil {
			return nil, nil, err
		}
		if po.PostNo == thread.ID && po.IsOP {
			thread.OP = po
		}
		posts = append(posts, *po)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return thread, posts, nil
}

func (p *PostgresStore) GetPost(ctx context.Context, boardID int16, postNo int64) (*domain.Post, error) {
	row := p.pool.QueryRow(ctx, `SELECT `+postColsWithMedia+` FROM `+postFrom+`
		WHERE p.board_id = $1 AND p.post_no = $2`, boardID, postNo)
	po, err := scanPostWithMedia(row)
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	return po, err
}

func (p *PostgresStore) ListThreadsPage(ctx context.Context, boardID int16, page, perPage int) ([]domain.Thread, int, error) {
	if page < 1 {
		page = 1
	}
	if perPage <= 0 {
		perPage = 25
	}
	var total int
	if err := p.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM threads WHERE board_id = $1 AND status = 'active'`, boardID,
	).Scan(&total); err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * perPage
	rows, err := p.pool.Query(ctx, `SELECT `+threadColsWithBoard+`
		FROM threads t JOIN boards b ON b.id = t.board_id
		WHERE t.board_id = $1 AND t.status = 'active'
		ORDER BY t.is_sticky DESC, t.bumped_at DESC, t.id DESC
		LIMIT $2 OFFSET $3`, boardID, perPage, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]domain.Thread, 0)
	for rows.Next() {
		t, err := scanThreadWithBoard(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *t)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	for i := range out {
		if err := p.attachThread(ctx, &out[i]); err != nil {
			return nil, 0, err
		}
	}
	return out, total, nil
}

func (p *PostgresStore) ListCatalog(ctx context.Context, boardID int16) ([]domain.Thread, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+threadColsWithBoard+`
		FROM threads t JOIN boards b ON b.id = t.board_id
		WHERE t.board_id = $1 AND t.status = 'active'
		ORDER BY t.is_sticky DESC, t.bumped_at DESC, t.id DESC`, boardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Thread, 0)
	for rows.Next() {
		t, err := scanThreadWithBoard(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if err := p.attachThread(ctx, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (p *PostgresStore) ListLatestThreads(ctx context.Context, limit int) ([]domain.Thread, error) {
	var lim any
	if limit > 0 {
		lim = limit
	}
	rows, err := p.pool.Query(ctx, `SELECT `+threadColsWithBoard+`
		FROM threads t JOIN boards b ON b.id = t.board_id
		WHERE t.status = 'active'
		ORDER BY t.bumped_at DESC, t.board_id ASC, t.id DESC
		LIMIT $1`, lim)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Thread, 0)
	for rows.Next() {
		t, err := scanThreadWithBoard(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if err := p.attachThread(ctx, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// releaseMediaTx decrements a media blob's ref_count inside tx.
func releaseMediaTx(ctx context.Context, tx pgx.Tx, hash string) error {
	if hash == "" {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE media_blobs SET ref_count = GREATEST(ref_count - 1, 0) WHERE hash = $1`, hash)
	return err
}

func (p *PostgresStore) DeletePost(ctx context.Context, boardID int16, postNo int64) (*domain.Post, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	row := tx.QueryRow(ctx, `SELECT `+postCols+` FROM posts p WHERE p.board_id = $1 AND p.post_no = $2 FOR UPDATE`, boardID, postNo)
	post, err := scanPost(row)
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `UPDATE posts SET is_deleted = TRUE WHERE board_id = $1 AND post_no = $2`, boardID, postNo); err != nil {
		return nil, err
	}
	if post.IsOP {
		if _, err := tx.Exec(ctx, `UPDATE threads SET status = 'pruned' WHERE board_id = $1 AND id = $2`, boardID, post.ThreadID); err != nil {
			return nil, err
		}
	}
	if !post.IsDeleted {
		if err := releaseMediaTx(ctx, tx, post.MediaHash); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	post.IsDeleted = true
	post.Media = nil
	if post.MediaHash != "" {
		if m, mErr := p.GetMedia(ctx, post.MediaHash); mErr == nil {
			post.Media = m
		}
	}
	return post, nil
}

func (p *PostgresStore) DeletePostFile(ctx context.Context, boardID int16, postNo int64) (*domain.Post, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	row := tx.QueryRow(ctx, `SELECT `+postCols+` FROM posts p WHERE p.board_id = $1 AND p.post_no = $2 FOR UPDATE`, boardID, postNo)
	post, err := scanPost(row)
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	if post.MediaHash != "" {
		if err := releaseMediaTx(ctx, tx, post.MediaHash); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE posts SET media_hash = '', original_filename = ''
		WHERE board_id = $1 AND post_no = $2`, boardID, postNo); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	post.MediaHash = ""
	post.OriginalFilename = ""
	post.Media = nil
	return post, nil
}

func (p *PostgresStore) SetThreadFlags(ctx context.Context, boardID int16, threadID int64, sticky, locked *bool) error {
	sets := make([]string, 0, 2)
	args := []any{boardID, threadID}
	if sticky != nil {
		args = append(args, *sticky)
		sets = append(sets, "is_sticky = $"+strconv.Itoa(len(args)))
	}
	if locked != nil {
		args = append(args, *locked)
		sets = append(sets, "is_locked = $"+strconv.Itoa(len(args)))
	}
	if len(sets) == 0 {
		var one int
		err := p.pool.QueryRow(ctx, `SELECT 1 FROM threads WHERE board_id = $1 AND id = $2`, boardID, threadID).Scan(&one)
		if isNoRows(err) {
			return ErrNotFound
		}
		return err
	}
	tag, err := p.pool.Exec(ctx,
		`UPDATE threads SET `+strings.Join(sets, ", ")+` WHERE board_id = $1 AND id = $2`, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *PostgresStore) ArchiveOldestThreads(ctx context.Context, boardID int16, keep int) ([]int64, error) {
	if keep < 0 {
		keep = 0
	}
	rows, err := p.pool.Query(ctx, `
		UPDATE threads SET status = 'archived'
		WHERE (board_id, id) IN (
			SELECT board_id, id FROM threads
			WHERE board_id = $1 AND status = 'active' AND is_sticky = FALSE
			ORDER BY bumped_at DESC, id DESC
			OFFSET $2
		)
		RETURNING id`, boardID, keep)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (p *PostgresStore) PruneExpiredThreads(ctx context.Context, olderThan time.Time) ([]int64, error) {
	rows, err := p.pool.Query(ctx, `
		UPDATE threads SET status = 'pruned'
		WHERE status IN ('active', 'archived') AND bumped_at < $1
		RETURNING id`, olderThan)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (p *PostgresStore) IncrementThreadViews(ctx context.Context, boardID int16, threadID int64, delta int64) error {
	tag, err := p.pool.Exec(ctx,
		`UPDATE threads SET view_count = view_count + $3 WHERE board_id = $1 AND id = $2`,
		boardID, threadID, delta)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *PostgresStore) GetStats(ctx context.Context) (domain.Stats, error) {
	var s domain.Stats
	now := time.Now().UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	err := p.pool.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM media_blobs WHERE ref_count > 0),
			(SELECT COUNT(*) FROM posts WHERE is_deleted = FALSE AND created_at >= $1),
			(SELECT COUNT(DISTINCT poster_id) FROM posts WHERE is_deleted = FALSE AND poster_id <> ''),
			(SELECT COUNT(*) FROM threads WHERE status <> 'pruned'),
			(SELECT COUNT(*) FROM posts WHERE is_deleted = FALSE)`,
		midnight,
	).Scan(&s.ImagesTotal, &s.PostsToday, &s.ActivePeople, &s.TotalThreads, &s.TotalPosts)
	if err != nil {
		return domain.Stats{}, err
	}
	return s, nil
}

// ---------------------------------------------------------------------------
// Search
// ---------------------------------------------------------------------------

func escapeSearchBody(raw string) string {
	esc := html.EscapeString(raw)
	esc = strings.ReplaceAll(esc, "\r\n", "\n")
	return strings.ReplaceAll(esc, "\n", "<br>")
}

func (p *PostgresStore) Search(ctx context.Context, boardSlug, query string, limit int) ([]domain.SearchResult, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	rows, err := p.pool.Query(ctx, `
		SELECT b.slug, b.title_ar, p.thread_id, p.post_no,
			CASE WHEN p.author_name = '' THEN p.verified_handle ELSE p.author_name END,
			p.body_raw, p.media_hash, p.created_at
		FROM posts p
		JOIN threads t ON t.board_id = p.board_id AND t.id = p.thread_id
		JOIN boards b ON b.id = p.board_id
		WHERE p.is_deleted = FALSE
			AND t.status <> 'pruned'
			AND ($1 = '' OR LOWER(b.slug) = LOWER($1))
			AND (
				p.body_raw ILIKE '%' || $2 || '%'
				OR p.author_name ILIKE '%' || $2 || '%'
				OR p.verified_handle ILIKE '%' || $2 || '%'
				OR (p.is_op AND t.subject ILIKE '%' || $2 || '%')
			)
		ORDER BY p.created_at DESC, p.post_no DESC
		LIMIT $3`, boardSlug, q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.SearchResult
	for rows.Next() {
		var r domain.SearchResult
		var bodyRaw string
		if err := rows.Scan(&r.BoardSlug, &r.BoardTitle, &r.ThreadID, &r.PostNo, &r.Author, &bodyRaw, &r.MediaHash, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.BodyHTML = escapeSearchBody(bodyRaw)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// Reports & moderation
// ---------------------------------------------------------------------------

func (p *PostgresStore) CreateReport(ctx context.Context, r *domain.Report) error {
	r.Status = "open"
	r.ResolvedAt = nil
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	} else {
		r.CreatedAt = r.CreatedAt.UTC()
	}
	err := p.pool.QueryRow(ctx, `
		INSERT INTO reports (board_id, post_no, thread_id, category, reason, status, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		RETURNING id`,
		r.BoardID, r.PostNo, r.ThreadID, r.Category, r.Reason, r.Status, r.CreatedAt,
	).Scan(&r.ID)
	if err != nil {
		return err
	}
	return nil
}

func (p *PostgresStore) ListReports(ctx context.Context, status string, limit int) ([]domain.Report, error) {
	var lim any
	if limit > 0 {
		lim = limit
	}
	rows, err := p.pool.Query(ctx, `
		SELECT id, board_id, post_no, thread_id, category, reason, status, created_at, resolved_at
		FROM reports
		WHERE ($1 = '' OR status = $1)
		ORDER BY created_at DESC, id DESC
		LIMIT $2`, status, lim)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Report, 0)
	for rows.Next() {
		var r domain.Report
		if err := rows.Scan(&r.ID, &r.BoardID, &r.PostNo, &r.ThreadID, &r.Category, &r.Reason, &r.Status, &r.CreatedAt, &r.ResolvedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p *PostgresStore) ResolveReport(ctx context.Context, id int64) error {
	tag, err := p.pool.Exec(ctx, `
		UPDATE reports SET status = 'resolved', resolved_at = NOW()
		WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// modLogHash computes the public audit-chain hash for an entry.
func modLogHash(prevHash string, createdAt time.Time, action, boardSlug string, postNo int64, reason, staffTag string) string {
	payload := prevHash + "|" +
		createdAt.UTC().Format(time.RFC3339Nano) + "|" +
		action + "|" +
		boardSlug + "|" +
		strconv.FormatInt(postNo, 10) + "|" +
		reason + "|" +
		staffTag
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func (p *PostgresStore) AddModLog(ctx context.Context, e *domain.ModLogEntry) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// Serialize chain appends so the prev-hash link cannot fork.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7261637279)`); err != nil {
		return err
	}

	prev := ""
	var last string
	err = tx.QueryRow(ctx, `SELECT hash FROM modlog ORDER BY id DESC LIMIT 1`).Scan(&last)
	if err == nil {
		prev = last
	} else if !isNoRows(err) {
		return err
	}

	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC()
	} else {
		e.CreatedAt = e.CreatedAt.UTC()
	}
	e.PrevHash = prev
	e.Hash = modLogHash(prev, e.CreatedAt, e.Action, e.BoardSlug, e.PostNo, e.Reason, e.StaffTag)

	err = tx.QueryRow(ctx, `
		INSERT INTO modlog (created_at, action, board_slug, post_no, thread_id, reason, staff_tag, prev_hash, hash)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		RETURNING id`,
		e.CreatedAt, e.Action, e.BoardSlug, e.PostNo, e.ThreadID, e.Reason, e.StaffTag, e.PrevHash, e.Hash,
	).Scan(&e.ID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (p *PostgresStore) ListModLog(ctx context.Context, limit int) ([]domain.ModLogEntry, error) {
	var lim any
	if limit > 0 {
		lim = limit
	}
	rows, err := p.pool.Query(ctx, `
		SELECT id, created_at, action, board_slug, post_no, thread_id, reason, staff_tag, prev_hash, hash
		FROM modlog
		ORDER BY id DESC
		LIMIT $1`, lim)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.ModLogEntry, 0)
	for rows.Next() {
		var e domain.ModLogEntry
		if err := rows.Scan(&e.ID, &e.CreatedAt, &e.Action, &e.BoardSlug, &e.PostNo, &e.ThreadID, &e.Reason, &e.StaffTag, &e.PrevHash, &e.Hash); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (p *PostgresStore) CreateBan(ctx context.Context, b *domain.Ban) error {
	if b.CreatedAt.IsZero() {
		b.CreatedAt = time.Now().UTC()
	} else {
		b.CreatedAt = b.CreatedAt.UTC()
	}
	err := p.pool.QueryRow(ctx, `
		INSERT INTO bans (token_hash, scope, board_slug, reason, expires_at, created_at)
		VALUES ($1,$2,$3,$4,$5,$6)
		RETURNING id`,
		b.TokenHash, b.Scope, b.BoardSlug, b.Reason, b.ExpiresAt, b.CreatedAt,
	).Scan(&b.ID)
	return err
}

func (p *PostgresStore) FindBan(ctx context.Context, tokenHash, boardSlug string, now time.Time) (*domain.Ban, error) {
	row := p.pool.QueryRow(ctx, `
		SELECT id, token_hash, scope, board_slug, reason, expires_at, created_at
		FROM bans
		WHERE token_hash = $1
			AND expires_at > $2
			AND (scope = 'global' OR board_slug = '' OR board_slug = $3)
		ORDER BY id ASC
		LIMIT 1`, tokenHash, now, boardSlug)
	var b domain.Ban
	err := row.Scan(&b.ID, &b.TokenHash, &b.Scope, &b.BoardSlug, &b.Reason, &b.ExpiresAt, &b.CreatedAt)
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// ---------------------------------------------------------------------------
// Staff accounts & members
// ---------------------------------------------------------------------------

func (p *PostgresStore) CreateStaff(ctx context.Context, u *domain.StaffUser) error {
	if u.CreatedAt.IsZero() {
		u.CreatedAt = time.Now().UTC()
	} else {
		u.CreatedAt = u.CreatedAt.UTC()
	}
	err := p.pool.QueryRow(ctx, `
		INSERT INTO staff_users (username, role, password_hash, totp_secret, totp_enabled, board_scope, disabled, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		RETURNING id`,
		u.Username, u.Role, u.PasswordHash, u.TOTPSecret, u.TOTPEnabled, u.BoardScope, u.Disabled, u.CreatedAt,
	).Scan(&u.ID)
	if isUniqueViolation(err) {
		return ErrAlreadyExists
	}
	return err
}

func (p *PostgresStore) GetStaffByUsername(ctx context.Context, username string) (*domain.StaffUser, error) {
	row := p.pool.QueryRow(ctx, `
		SELECT id, username, role, password_hash, totp_secret, totp_enabled, board_scope, disabled, created_at
		FROM staff_users WHERE LOWER(username) = LOWER($1)`, username)
	var u domain.StaffUser
	err := row.Scan(&u.ID, &u.Username, &u.Role, &u.PasswordHash, &u.TOTPSecret, &u.TOTPEnabled, &u.BoardScope, &u.Disabled, &u.CreatedAt)
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (p *PostgresStore) CountStaff(ctx context.Context) (int, error) {
	var n int
	err := p.pool.QueryRow(ctx, `SELECT COUNT(*) FROM staff_users`).Scan(&n)
	return n, err
}

func (p *PostgresStore) GetMemberBySubject(ctx context.Context, subject string) (*domain.Member, error) {
	row := p.pool.QueryRow(ctx, `
		SELECT id, subject, handle, display_name, created_at
		FROM members WHERE subject = $1`, subject)
	var m domain.Member
	err := row.Scan(&m.ID, &m.Subject, &m.Handle, &m.DisplayName, &m.CreatedAt)
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (p *PostgresStore) UpsertMember(ctx context.Context, m *domain.Member) error {
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now().UTC()
	}
	err := p.pool.QueryRow(ctx, `
		INSERT INTO members (subject, handle, display_name, created_at)
		VALUES ($1,$2,$3,$4)
		ON CONFLICT (subject) DO UPDATE
			SET handle = EXCLUDED.handle, display_name = EXCLUDED.display_name
		RETURNING id, created_at`,
		m.Subject, m.Handle, m.DisplayName, m.CreatedAt,
	).Scan(&m.ID, &m.CreatedAt)
	return err
}
