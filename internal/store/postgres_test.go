package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/PoorDoomer/Rani/internal/domain"
)

// newTestPostgres connects to RANI_TEST_DATABASE_URL and runs Migrate.
// The whole test is skipped when the env var is empty.
func newTestPostgres(t *testing.T) *PostgresStore {
	t.Helper()
	dsn := os.Getenv("RANI_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("RANI_TEST_DATABASE_URL not set; skipping PostgreSQL store tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	st, err := NewPostgres(ctx, dsn)
	if err != nil {
		t.Fatalf("NewPostgres: %v", err)
	}
	if err := st.Migrate(ctx); err != nil {
		st.Close()
		t.Fatalf("Migrate: %v", err)
	}
	t.Cleanup(st.Close)
	return st
}

func TestPostgresCreateThreadAndReply(t *testing.T) {
	st := newTestPostgres(t)
	ctx := context.Background()

	slug := fmt.Sprintf("test_%d", time.Now().UnixNano())
	board := &domain.Board{
		Slug:             slug,
		TitleAr:          "تجربة",
		DefaultAnon:      "Charmol",
		BumpLimit:        300,
		MaxActiveThreads: 2,
		ImageRequiredOP:  false,
	}
	if err := st.CreateBoard(ctx, board); err != nil {
		t.Fatalf("CreateBoard: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.pool.Exec(context.Background(), `DELETE FROM posts WHERE board_id = $1`, board.ID)
		_, _ = st.pool.Exec(context.Background(), `DELETE FROM threads WHERE board_id = $1`, board.ID)
		_, _ = st.pool.Exec(context.Background(), `DELETE FROM boards WHERE id = $1`, board.ID)
	})

	// Board lookups.
	gotBoard, err := st.GetBoardBySlug(ctx, slug)
	if err != nil {
		t.Fatalf("GetBoardBySlug: %v", err)
	}
	if gotBoard.ID != board.ID || gotBoard.TitleAr != "تجربة" {
		t.Fatalf("unexpected board: %+v", gotBoard)
	}

	// Create three threads on a board that keeps only 2 active -> oldest archived.
	var threads []*domain.Thread
	for i := 0; i < 3; i++ {
		th := &domain.Thread{Subject: fmt.Sprintf("thread %d", i)}
		op := &domain.Post{BodyRaw: fmt.Sprintf("op body %d", i), BodyHTML: fmt.Sprintf("op body %d", i)}
		archived, err := st.CreateThread(ctx, board, th, op)
		if err != nil {
			t.Fatalf("CreateThread %d: %v", i, err)
		}
		if i < 2 && len(archived) != 0 {
			t.Fatalf("CreateThread %d unexpectedly archived %v", i, archived)
		}
		if i == 2 {
			if len(archived) != 1 || archived[0] != threads[0].ID {
				t.Fatalf("expected oldest thread %d archived, got %v", threads[0].ID, archived)
			}
		}
		if op.PostNo != th.ID || op.ThreadID != th.ID || !op.IsOP {
			t.Fatalf("OP not linked to thread: th=%+v op=%+v", th, op)
		}
		if op.AuthorName == "" {
			t.Fatalf("expected default author name")
		}
		threads = append(threads, th)
	}
	if threads[0].ID != 1 || threads[1].ID != 2 || threads[2].ID != 3 {
		t.Fatalf("unexpected post numbering: %d %d %d", threads[0].ID, threads[1].ID, threads[2].ID)
	}

	// Reply to thread 2; it should bump and increment counters.
	reply := &domain.Post{
		BoardID:   board.ID,
		ThreadID:  threads[1].ID,
		BodyRaw:   "first reply",
		BodyHTML:  "first reply",
		MediaHash: "deadbeef",
	}
	updated, err := st.CreateReply(ctx, board, reply, true)
	if err != nil {
		t.Fatalf("CreateReply: %v", err)
	}
	if reply.PostNo != 4 {
		t.Fatalf("expected reply post_no 4, got %d", reply.PostNo)
	}
	if updated.ReplyCount != 1 || updated.ImageCount != 1 {
		t.Fatalf("unexpected thread counters: %+v", updated)
	}

	// GetThread returns OP + reply.
	th, posts, err := st.GetThread(ctx, board.ID, threads[1].ID)
	if err != nil {
		t.Fatalf("GetThread: %v", err)
	}
	if th.OP == nil || th.OP.PostNo != threads[1].ID {
		t.Fatalf("thread OP missing: %+v", th)
	}
	if len(posts) != 2 || posts[0].PostNo != threads[1].ID || posts[1].PostNo != reply.PostNo {
		t.Fatalf("unexpected posts: %+v", posts)
	}

	// Locked threads reject replies.
	locked := true
	if err := st.SetThreadFlags(ctx, board.ID, threads[1].ID, nil, &locked); err != nil {
		t.Fatalf("SetThreadFlags: %v", err)
	}
	lockedReply := &domain.Post{BoardID: board.ID, ThreadID: threads[1].ID, BodyRaw: "nope"}
	if _, err := st.CreateReply(ctx, board, lockedReply, true); !errors.Is(err, ErrThreadLocked) {
		t.Fatalf("expected ErrThreadLocked, got %v", err)
	}

	// Deleting the OP prunes the thread.
	if _, err := st.DeletePost(ctx, board.ID, threads[1].ID); err != nil {
		t.Fatalf("DeletePost: %v", err)
	}
	if _, _, err := st.GetThread(ctx, board.ID, threads[1].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after OP delete, got %v", err)
	}

	// ListThreadsPage reports only active threads (threads 3 and 4's thread... i.e. 1 archived, 2 pruned -> 1 active).
	page, total, err := st.ListThreadsPage(ctx, board.ID, 1, 15)
	if err != nil {
		t.Fatalf("ListThreadsPage: %v", err)
	}
	if total != 1 || len(page) != 1 || page[0].ID != threads[2].ID {
		t.Fatalf("unexpected page: total=%d page=%+v", total, page)
	}

	// Media upsert increments ref_count, release decrements.
	m := &domain.Media{BLAKE3: slug + "_media", MimeType: "image/webp", SizeBytes: 10, Width: 5, Height: 5}
	m1, err := st.UpsertMedia(ctx, m)
	if err != nil {
		t.Fatalf("UpsertMedia: %v", err)
	}
	if m1.RefCount != 1 {
		t.Fatalf("expected ref_count 1, got %d", m1.RefCount)
	}
	m2, err := st.UpsertMedia(ctx, m)
	if err != nil {
		t.Fatalf("UpsertMedia again: %v", err)
	}
	if m2.RefCount != 2 {
		t.Fatalf("expected ref_count 2, got %d", m2.RefCount)
	}
	if err := st.ReleaseMedia(ctx, m.BLAKE3); err != nil {
		t.Fatalf("ReleaseMedia: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.pool.Exec(context.Background(), `DELETE FROM media_blobs WHERE hash = $1`, m.BLAKE3)
	})

	// Modlog hash chain links entries.
	e1 := &domain.ModLogEntry{Action: "delete", BoardSlug: slug, PostNo: 1, Reason: "test", StaffTag: "Mod #01"}
	e2 := &domain.ModLogEntry{Action: "lock", BoardSlug: slug, PostNo: 2, Reason: "test", StaffTag: "Mod #01"}
	if err := st.AddModLog(ctx, e1); err != nil {
		t.Fatalf("AddModLog 1: %v", err)
	}
	if err := st.AddModLog(ctx, e2); err != nil {
		t.Fatalf("AddModLog 2: %v", err)
	}
	if e1.Hash == "" || e2.PrevHash != e1.Hash || e2.Hash == "" || e2.Hash == e1.Hash {
		t.Fatalf("bad modlog chain: e1=%+v e2=%+v", e1, e2)
	}
	t.Cleanup(func() {
		_, _ = st.pool.Exec(context.Background(), `DELETE FROM modlog WHERE id = ANY($1)`, []int64{e1.ID, e2.ID})
	})

	// Ping works.
	if err := st.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
}
