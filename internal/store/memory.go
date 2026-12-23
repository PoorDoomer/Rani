package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"html"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PoorDoomer/Rani/internal/domain"
)

// MemoryStore is an in-memory Store implementation for local use and tests.
type MemoryStore struct {
	mu sync.RWMutex

	boards     map[int16]*domain.Board
	media      map[string]*domain.Media
	threads    map[int16]map[int64]*domain.Thread
	posts      map[int16]map[int64]*domain.Post
	nextPostNo map[int16]int64

	reports      map[int64]*domain.Report
	nextReportID int64

	modLog       []domain.ModLogEntry
	nextModLogID int64

	bans      map[int64]*domain.Ban
	nextBanID int64

	staff       map[int64]*domain.StaffUser
	nextStaffID int64

	members      map[string]*domain.Member
	nextMemberID int64
}

// NewMemory returns an empty, ready-to-use in-memory store.
func NewMemory() *MemoryStore {
	return &MemoryStore{
		boards:     make(map[int16]*domain.Board),
		media:      make(map[string]*domain.Media),
		threads:    make(map[int16]map[int64]*domain.Thread),
		posts:      make(map[int16]map[int64]*domain.Post),
		nextPostNo: make(map[int16]int64),
		reports:    make(map[int64]*domain.Report),
		bans:       make(map[int64]*domain.Ban),
		staff:      make(map[int64]*domain.StaffUser),
		members:    make(map[string]*domain.Member),
	}
}

func (s *MemoryStore) Ping(ctx context.Context) error { return nil }
func (s *MemoryStore) Close()                         {}

// ---------- helpers ----------

func (s *MemoryStore) boardPosts(boardID int16) map[int64]*domain.Post {
	m := s.posts[boardID]
	if m == nil {
		m = make(map[int64]*domain.Post)
		s.posts[boardID] = m
	}
	return m
}

func (s *MemoryStore) boardThreads(boardID int16) map[int64]*domain.Thread {
	m := s.threads[boardID]
	if m == nil {
		m = make(map[int64]*domain.Thread)
		s.threads[boardID] = m
	}
	return m
}

func (s *MemoryStore) allocPostNoLocked(boardID int16) int64 {
	n := s.nextPostNo[boardID]
	if n < 1 {
		n = 1
	}
	s.nextPostNo[boardID] = n + 1
	return n
}

func (s *MemoryStore) mediaFor(hash string) *domain.Media {
	if hash == "" {
		return nil
	}
	m := s.media[hash]
	if m == nil {
		return nil
	}
	cp := *m
	return &cp
}

func (s *MemoryStore) copyPostLocked(p *domain.Post) *domain.Post {
	if p == nil {
		return nil
	}
	cp := *p
	cp.Media = nil
	if cp.MediaHash != "" {
		cp.Media = s.mediaFor(cp.MediaHash)
	}
	if p.DeleteTokenHash != nil {
		cp.DeleteTokenHash = append([]byte(nil), p.DeleteTokenHash...)
	}
	if p.IPTokenHash != nil {
		cp.IPTokenHash = append([]byte(nil), p.IPTokenHash...)
	}
	return &cp
}

func (s *MemoryStore) lastRepliesLocked(boardID int16, threadID int64) []domain.Post {
	posts := s.posts[boardID]
	var replies []*domain.Post
	for _, p := range posts {
		if p.ThreadID == threadID && !p.IsOP && !p.IsDeleted {
			replies = append(replies, p)
		}
	}
	sort.Slice(replies, func(i, j int) bool { return replies[i].PostNo < replies[j].PostNo })
	if len(replies) > 3 {
		replies = replies[len(replies)-3:]
	}
	out := make([]domain.Post, 0, len(replies))
	for _, p := range replies {
		out = append(out, *s.copyPostLocked(p))
	}
	return out
}

// copyThreadLocked copies a thread and optionally attaches OP, last replies and board info.
func (s *MemoryStore) copyThreadLocked(t *domain.Thread, attach bool) domain.Thread {
	cp := *t
	cp.OP = nil
	cp.LastReplies = nil
	if b := s.boards[t.BoardID]; b != nil {
		if cp.BoardSlug == "" {
			cp.BoardSlug = b.Slug
		}
		if cp.BoardTitle == "" {
			cp.BoardTitle = b.TitleAr
		}
	}
	if attach {
		if op := s.posts[t.BoardID][t.OPPostNo]; op != nil {
			cp.OP = s.copyPostLocked(op)
		}
		cp.LastReplies = s.lastRepliesLocked(t.BoardID, t.ID)
	}
	return cp
}

// ---------- Boards ----------

func (s *MemoryStore) ListBoards(ctx context.Context) ([]domain.Board, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.Board, 0, len(s.boards))
	for _, b := range s.boards {
		cp := *b
		active := 0
		for _, t := range s.threads[b.ID] {
			if t.Status == "active" {
				active++
			}
		}
		cp.ActiveThreadCount = active
		var postCount int64
		for _, p := range s.posts[b.ID] {
			if !p.IsDeleted {
				postCount++
			}
		}
		cp.PostCount = postCount
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *MemoryStore) GetBoardBySlug(ctx context.Context, slug string) (*domain.Board, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, b := range s.boards {
		if strings.EqualFold(b.Slug, slug) {
			cp := *b
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func (s *MemoryStore) CreateBoard(ctx context.Context, b *domain.Board) error {
	if b == nil {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var maxID int16
	for id, existing := range s.boards {
		if strings.EqualFold(existing.Slug, b.Slug) {
			return ErrAlreadyExists
		}
		if id > maxID {
			maxID = id
		}
	}
	if b.ID == 0 {
		b.ID = maxID + 1
	}
	cp := *b
	s.boards[cp.ID] = &cp
	return nil
}

func (s *MemoryStore) UpdateBoard(ctx context.Context, b *domain.Board) error {
	if b == nil {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.boards[b.ID]; !ok {
		return ErrNotFound
	}
	cp := *b
	s.boards[cp.ID] = &cp
	return nil
}

// ---------- Media ----------

func (s *MemoryStore) UpsertMedia(ctx context.Context, m *domain.Media) (*domain.Media, error) {
	if m == nil {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := m.BLAKE3
	if existing, ok := s.media[key]; ok {
		existing.RefCount++
		cp := *existing
		return &cp, nil
	}
	cp := *m
	if cp.RefCount <= 0 {
		cp.RefCount = 1
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	s.media[key] = &cp
	out := cp
	return &out, nil
}

func (s *MemoryStore) GetMedia(ctx context.Context, hash string) (*domain.Media, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.media[hash]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *m
	return &cp, nil
}

func (s *MemoryStore) ReleaseMedia(ctx context.Context, hash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.media[hash]
	if !ok {
		return nil
	}
	if m.RefCount > 0 {
		m.RefCount--
	}
	return nil
}

// ---------- Threads & posts ----------

func (s *MemoryStore) CreateThread(ctx context.Context, board *domain.Board, thread *domain.Thread, op *domain.Post) ([]int64, error) {
	if board == nil || thread == nil || op == nil {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC()
	postNo := s.allocPostNoLocked(board.ID)

	op.BoardID = board.ID
	op.PostNo = postNo
	op.IsOP = true
	op.ThreadID = postNo
	op.IsDeleted = false
	if op.CreatedAt.IsZero() {
		op.CreatedAt = now
	} else {
		op.CreatedAt = op.CreatedAt.UTC()
	}

	thread.ID = postNo
	thread.BoardID = board.ID
	thread.OPPostNo = postNo
	thread.Status = "active"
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

	s.boardPosts(board.ID)[postNo] = clonePost(op)
	tcp := *thread
	tcp.OP = nil
	tcp.LastReplies = nil
	s.boardThreads(board.ID)[thread.ID] = &tcp

	var archived []int64
	maxActive := board.MaxActiveThreads
	if maxActive > 0 {
		active := s.activeThreadsLocked(board.ID)
		if len(active) > maxActive {
			sort.Slice(active, func(i, j int) bool {
				if !active[i].BumpedAt.Equal(active[j].BumpedAt) {
					return active[i].BumpedAt.Before(active[j].BumpedAt)
				}
				return active[i].ID < active[j].ID
			})
			for _, t := range active {
				if len(s.activeThreadsLocked(board.ID)) <= maxActive {
					break
				}
				if t.IsSticky || t.ID == thread.ID {
					continue
				}
				t.Status = "archived"
				archived = append(archived, t.ID)
			}
		}
	}
	return archived, nil
}

func clonePost(p *domain.Post) *domain.Post {
	cp := *p
	cp.Media = nil
	if p.DeleteTokenHash != nil {
		cp.DeleteTokenHash = append([]byte(nil), p.DeleteTokenHash...)
	}
	if p.IPTokenHash != nil {
		cp.IPTokenHash = append([]byte(nil), p.IPTokenHash...)
	}
	return &cp
}

func (s *MemoryStore) activeThreadsLocked(boardID int16) []*domain.Thread {
	var out []*domain.Thread
	for _, t := range s.threads[boardID] {
		if t.Status == "active" {
			out = append(out, t)
		}
	}
	return out
}

func (s *MemoryStore) CreateReply(ctx context.Context, board *domain.Board, post *domain.Post, bump bool) (*domain.Thread, error) {
	if board == nil || post == nil {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	t := s.threads[board.ID][post.ThreadID]
	if t == nil {
		return nil, ErrNotFound
	}
	if t.IsLocked {
		return nil, ErrThreadLocked
	}

	now := time.Now().UTC()
	postNo := s.allocPostNoLocked(board.ID)
	post.BoardID = board.ID
	post.PostNo = postNo
	post.IsOP = false
	post.IsDeleted = false
	if post.CreatedAt.IsZero() {
		post.CreatedAt = now
	} else {
		post.CreatedAt = post.CreatedAt.UTC()
	}

	t.ReplyCount++
	if post.MediaHash != "" {
		t.ImageCount++
	}
	bumpLimit := board.BumpLimit
	if bumpLimit <= 0 {
		bumpLimit = 300
	}
	if bump && t.ReplyCount <= bumpLimit {
		t.BumpedAt = post.CreatedAt
	}

	s.boardPosts(board.ID)[postNo] = clonePost(post)

	cp := s.copyThreadLocked(t, true)
	return &cp, nil
}

func (s *MemoryStore) GetThread(ctx context.Context, boardID int16, opNo int64) (*domain.Thread, []domain.Post, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t := s.threads[boardID][opNo]
	if t == nil || t.Status == "pruned" {
		return nil, nil, ErrNotFound
	}
	cp := s.copyThreadLocked(t, true)

	var posts []*domain.Post
	for _, p := range s.posts[boardID] {
		if p.ThreadID == opNo && !p.IsDeleted {
			posts = append(posts, p)
		}
	}
	sort.Slice(posts, func(i, j int) bool { return posts[i].PostNo < posts[j].PostNo })
	out := make([]domain.Post, 0, len(posts))
	for _, p := range posts {
		out = append(out, *s.copyPostLocked(p))
	}
	return &cp, out, nil
}

func (s *MemoryStore) GetPost(ctx context.Context, boardID int16, postNo int64) (*domain.Post, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p := s.posts[boardID][postNo]
	if p == nil {
		return nil, ErrNotFound
	}
	return s.copyPostLocked(p), nil
}

func (s *MemoryStore) ListThreadsPage(ctx context.Context, boardID int16, page, perPage int) ([]domain.Thread, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if page < 1 {
		page = 1
	}
	if perPage <= 0 {
		perPage = 25
	}
	active := s.activeThreadsLocked(boardID)
	sort.Slice(active, func(i, j int) bool {
		if active[i].IsSticky != active[j].IsSticky {
			return active[i].IsSticky
		}
		if !active[i].BumpedAt.Equal(active[j].BumpedAt) {
			return active[i].BumpedAt.After(active[j].BumpedAt)
		}
		return active[i].ID > active[j].ID
	})
	total := len(active)
	start := (page - 1) * perPage
	if start >= total {
		return []domain.Thread{}, total, nil
	}
	end := start + perPage
	if end > total {
		end = total
	}
	out := make([]domain.Thread, 0, end-start)
	for _, t := range active[start:end] {
		out = append(out, s.copyThreadLocked(t, true))
	}
	return out, total, nil
}

func (s *MemoryStore) ListCatalog(ctx context.Context, boardID int16) ([]domain.Thread, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	active := s.activeThreadsLocked(boardID)
	sort.Slice(active, func(i, j int) bool {
		if active[i].IsSticky != active[j].IsSticky {
			return active[i].IsSticky
		}
		if !active[i].BumpedAt.Equal(active[j].BumpedAt) {
			return active[i].BumpedAt.After(active[j].BumpedAt)
		}
		return active[i].ID > active[j].ID
	})
	out := make([]domain.Thread, 0, len(active))
	for _, t := range active {
		cp := s.copyThreadLocked(t, false)
		if op := s.posts[t.BoardID][t.OPPostNo]; op != nil {
			cp.OP = s.copyPostLocked(op)
		}
		out = append(out, cp)
	}
	return out, nil
}

func (s *MemoryStore) DeletePost(ctx context.Context, boardID int16, postNo int64) (*domain.Post, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.posts[boardID][postNo]
	if p == nil {
		return nil, ErrNotFound
	}
	if !p.IsDeleted {
		p.IsDeleted = true
		if p.MediaHash != "" {
			if m := s.media[p.MediaHash]; m != nil && m.RefCount > 0 {
				m.RefCount--
			}
		}
	}
	if p.IsOP {
		for _, t := range s.threads[boardID] {
			if t.ID == p.PostNo || t.OPPostNo == p.PostNo {
				t.Status = "pruned"
			}
		}
	}
	return s.copyPostLocked(p), nil
}

func (s *MemoryStore) DeletePostFile(ctx context.Context, boardID int16, postNo int64) (*domain.Post, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.posts[boardID][postNo]
	if p == nil {
		return nil, ErrNotFound
	}
	if p.MediaHash != "" {
		if m := s.media[p.MediaHash]; m != nil && m.RefCount > 0 {
			m.RefCount--
		}
	}
	p.MediaHash = ""
	p.OriginalFilename = ""
	p.Media = nil
	return s.copyPostLocked(p), nil
}

func (s *MemoryStore) SetThreadFlags(ctx context.Context, boardID int16, threadID int64, sticky, locked *bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.threads[boardID][threadID]
	if t == nil {
		return ErrNotFound
	}
	if sticky != nil {
		t.IsSticky = *sticky
	}
	if locked != nil {
		t.IsLocked = *locked
	}
	return nil
}

func (s *MemoryStore) ArchiveOldestThreads(ctx context.Context, boardID int16, keep int) ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if keep < 0 {
		keep = 0
	}
	active := s.activeThreadsLocked(boardID)
	sort.Slice(active, func(i, j int) bool {
		if !active[i].BumpedAt.Equal(active[j].BumpedAt) {
			return active[i].BumpedAt.Before(active[j].BumpedAt)
		}
		return active[i].ID < active[j].ID
	})
	var archived []int64
	remaining := len(active)
	for _, t := range active {
		if remaining <= keep {
			break
		}
		if t.IsSticky {
			continue
		}
		t.Status = "archived"
		archived = append(archived, t.ID)
		remaining--
	}
	return archived, nil
}

func (s *MemoryStore) PruneExpiredThreads(ctx context.Context, olderThan time.Time) ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var boards []int16
	for id := range s.threads {
		boards = append(boards, id)
	}
	sort.Slice(boards, func(i, j int) bool { return boards[i] < boards[j] })

	var out []int64
	for _, bid := range boards {
		var ids []int64
		for id := range s.threads[bid] {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, id := range ids {
			t := s.threads[bid][id]
			if (t.Status == "active" || t.Status == "archived") && t.BumpedAt.Before(olderThan) {
				t.Status = "pruned"
				out = append(out, id)
			}
		}
	}
	return out, nil
}

func (s *MemoryStore) IncrementThreadViews(ctx context.Context, boardID int16, threadID int64, delta int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.threads[boardID][threadID]
	if t == nil {
		return ErrNotFound
	}
	t.ViewCount += delta
	return nil
}

func (s *MemoryStore) GetStats(ctx context.Context) (domain.Stats, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var st domain.Stats
	for _, m := range s.media {
		if m.RefCount > 0 {
			st.ImagesTotal++
		}
	}
	now := time.Now().UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	people := make(map[string]struct{})
	for _, byBoard := range s.posts {
		for _, p := range byBoard {
			if p.IsDeleted {
				continue
			}
			st.TotalPosts++
			if !p.CreatedAt.Before(midnight) {
				st.PostsToday++
			}
			if p.PosterID != "" {
				people[p.PosterID] = struct{}{}
			}
		}
	}
	st.ActivePeople = int64(len(people))
	for _, byBoard := range s.threads {
		for _, t := range byBoard {
			if t.Status != "pruned" {
				st.TotalThreads++
			}
		}
	}
	return st, nil
}

func searchBodyHTML(raw string) string {
	esc := html.EscapeString(raw)
	esc = strings.ReplaceAll(esc, "\r\n", "\n")
	esc = strings.ReplaceAll(esc, "\n", "<br>")
	return esc
}

func (s *MemoryStore) Search(ctx context.Context, boardSlug, query string, limit int) ([]domain.SearchResult, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	ql := strings.ToLower(q)
	if limit <= 0 {
		limit = 20
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []domain.SearchResult
	for bid, byBoard := range s.posts {
		b := s.boards[bid]
		if boardSlug != "" {
			if b == nil || !strings.EqualFold(b.Slug, boardSlug) {
				continue
			}
		}
		slug, title := boardSlug, ""
		if b != nil {
			slug, title = b.Slug, b.TitleAr
		}
		for _, p := range byBoard {
			if p.IsDeleted {
				continue
			}
			t := s.threads[bid][p.ThreadID]
			if t != nil && t.Status == "pruned" {
				continue
			}
			hay := []string{p.BodyRaw, p.AuthorName, p.VerifiedHandle}
			if p.IsOP && t != nil && t.Subject != "" {
				hay = append(hay, t.Subject)
			}
			matched := false
			for _, h := range hay {
				if h != "" && strings.Contains(strings.ToLower(h), ql) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
			author := p.AuthorName
			if author == "" {
				author = p.VerifiedHandle
			}
			results = append(results, domain.SearchResult{
				BoardSlug:  slug,
				BoardTitle: title,
				ThreadID:   p.ThreadID,
				PostNo:     p.PostNo,
				Author:     author,
				BodyHTML:   searchBodyHTML(p.BodyRaw),
				MediaHash:  p.MediaHash,
				CreatedAt:  p.CreatedAt,
			})
		}
	}
	sort.Slice(results, func(i, j int) bool {
		if !results[i].CreatedAt.Equal(results[j].CreatedAt) {
			return results[i].CreatedAt.After(results[j].CreatedAt)
		}
		return results[i].PostNo > results[j].PostNo
	})
	if len(results) > limit {
		results = results[:limit]
	}
	return results, nil
}

// ---------- Reports & moderation ----------

func (s *MemoryStore) CreateReport(ctx context.Context, r *domain.Report) error {
	if r == nil {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextReportID++
	r.ID = s.nextReportID
	r.Status = "open"
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	} else {
		r.CreatedAt = r.CreatedAt.UTC()
	}
	cp := *r
	s.reports[cp.ID] = &cp
	return nil
}

func (s *MemoryStore) ListReports(ctx context.Context, status string, limit int) ([]domain.Report, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []domain.Report
	for _, r := range s.reports {
		if status != "" && r.Status != status {
			continue
		}
		cp := *r
		if r.ResolvedAt != nil {
			t := *r.ResolvedAt
			cp.ResolvedAt = &t
		}
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *MemoryStore) ResolveReport(ctx context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.reports[id]
	if !ok {
		return ErrNotFound
	}
	now := time.Now().UTC()
	r.Status = "resolved"
	r.ResolvedAt = &now
	return nil
}

func (s *MemoryStore) AddModLog(ctx context.Context, e *domain.ModLogEntry) error {
	if e == nil {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := ""
	if n := len(s.modLog); n > 0 {
		prev = s.modLog[n-1].Hash
	}
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC()
	} else {
		e.CreatedAt = e.CreatedAt.UTC()
	}
	e.PrevHash = prev
	payload := prev + "|" + e.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + e.Action + "|" + e.BoardSlug + "|" + strconv.FormatInt(e.PostNo, 10) + "|" + e.Reason + "|" + e.StaffTag
	sum := sha256.Sum256([]byte(payload))
	e.Hash = hex.EncodeToString(sum[:])
	s.nextModLogID++
	e.ID = s.nextModLogID
	cp := *e
	s.modLog = append(s.modLog, cp)
	return nil
}

func (s *MemoryStore) ListModLog(ctx context.Context, limit int) ([]domain.ModLogEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.ModLogEntry, 0, len(s.modLog))
	for i := len(s.modLog) - 1; i >= 0; i-- {
		out = append(out, s.modLog[i])
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *MemoryStore) CreateBan(ctx context.Context, b *domain.Ban) error {
	if b == nil {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextBanID++
	b.ID = s.nextBanID
	if b.CreatedAt.IsZero() {
		b.CreatedAt = time.Now().UTC()
	} else {
		b.CreatedAt = b.CreatedAt.UTC()
	}
	cp := *b
	s.bans[cp.ID] = &cp
	return nil
}

func (s *MemoryStore) FindBan(ctx context.Context, tokenHash, boardSlug string, now time.Time) (*domain.Ban, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var best *domain.Ban
	var bestID int64
	for id, b := range s.bans {
		if b.TokenHash != tokenHash {
			continue
		}
		if b.BoardSlug != "" && b.BoardSlug != boardSlug {
			continue
		}
		if !b.ExpiresAt.After(now) {
			continue
		}
		if best == nil || id < bestID {
			cp := *b
			best = &cp
			bestID = id
		}
	}
	if best == nil {
		return nil, ErrNotFound
	}
	return best, nil
}

// ---------- Staff & members ----------

func (s *MemoryStore) CreateStaff(ctx context.Context, u *domain.StaffUser) error {
	if u == nil {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.staff {
		if strings.EqualFold(existing.Username, u.Username) {
			return ErrAlreadyExists
		}
	}
	s.nextStaffID++
	u.ID = s.nextStaffID
	if u.CreatedAt.IsZero() {
		u.CreatedAt = time.Now().UTC()
	}
	cp := *u
	s.staff[cp.ID] = &cp
	return nil
}

func (s *MemoryStore) GetStaffByUsername(ctx context.Context, username string) (*domain.StaffUser, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, u := range s.staff {
		if strings.EqualFold(u.Username, username) {
			cp := *u
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func (s *MemoryStore) CountStaff(ctx context.Context) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.staff), nil
}

func (s *MemoryStore) GetMemberBySubject(ctx context.Context, subject string) (*domain.Member, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.members[subject]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *m
	return &cp, nil
}

func (s *MemoryStore) UpsertMember(ctx context.Context, m *domain.Member) error {
	if m == nil {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.members[m.Subject]; ok {
		existing.Handle = m.Handle
		existing.DisplayName = m.DisplayName
		m.ID = existing.ID
		if m.CreatedAt.IsZero() {
			m.CreatedAt = existing.CreatedAt
		}
		return nil
	}
	s.nextMemberID++
	m.ID = s.nextMemberID
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now().UTC()
	}
	cp := *m
	s.members[cp.Subject] = &cp
	return nil
}

func (s *MemoryStore) ListLatestThreads(ctx context.Context, limit int) ([]domain.Thread, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var all []*domain.Thread
	for _, byBoard := range s.threads {
		for _, t := range byBoard {
			if t.Status == "active" {
				all = append(all, t)
			}
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].BumpedAt.Equal(all[j].BumpedAt) {
			return all[i].BumpedAt.After(all[j].BumpedAt)
		}
		if all[i].BoardID != all[j].BoardID {
			return all[i].BoardID < all[j].BoardID
		}
		return all[i].ID > all[j].ID
	})
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	out := make([]domain.Thread, 0, len(all))
	for _, t := range all {
		cp := s.copyThreadLocked(t, true)
		if cp.BoardSlug == "" && s.boards[t.BoardID] != nil {
			cp.BoardSlug = s.boards[t.BoardID].Slug
		}
		if cp.BoardTitle == "" && s.boards[t.BoardID] != nil {
			cp.BoardTitle = s.boards[t.BoardID].TitleAr
		}
		out = append(out, cp)
	}
	return out, nil
}
