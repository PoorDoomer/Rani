package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PoorDoomer/Rani/internal/domain"
)

func testBoard() *domain.Board {
	return &domain.Board{ID: 1, Slug: "dahk", TitleAr: "ضحك", BumpLimit: 2, MaxActiveThreads: 2}
}

func TestCreateThreadReplyBumpLimitLockAndOverflow(t *testing.T) {
	ctx := context.Background()
	st := NewMemory()
	b := testBoard()

	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	th := &domain.Thread{Subject: "first"}
	op := &domain.Post{AuthorName: "Anon", BodyRaw: "op body", CreatedAt: t0}
	archived, err := st.CreateThread(ctx, b, th, op)
	if err != nil || len(archived) != 0 {
		t.Fatalf("CreateThread: archived=%v err=%v", archived, err)
	}
	if th.ID != 1 || th.OPPostNo != 1 || th.Status != "active" {
		t.Fatalf("thread not initialized: %+v", th)
	}
	if op.PostNo != 1 || op.ThreadID != 1 || !op.IsOP || op.BoardID != 1 {
		t.Fatalf("op not initialized: %+v", op)
	}

	// Bumps while ReplyCount <= BumpLimit (2).
	r1 := &domain.Post{ThreadID: 1, BodyRaw: "r1", CreatedAt: t0.Add(time.Minute)}
	updated, err := st.CreateReply(ctx, b, r1, true)
	if err != nil {
		t.Fatalf("reply1: %v", err)
	}
	if r1.PostNo != 2 || updated.ReplyCount != 1 || !updated.BumpedAt.Equal(r1.CreatedAt) {
		t.Fatalf("reply1 state: post=%+v thread=%+v", r1, updated)
	}
	r2 := &domain.Post{ThreadID: 1, BodyRaw: "r2", CreatedAt: t0.Add(2 * time.Minute)}
	updated, err = st.CreateReply(ctx, b, r2, true)
	if err != nil || !updated.BumpedAt.Equal(r2.CreatedAt) || updated.ReplyCount != 2 {
		t.Fatalf("reply2 should bump: %+v err=%v", updated, err)
	}
	// Reply 3 exceeds bump limit: no bump.
	r3 := &domain.Post{ThreadID: 1, BodyRaw: "r3", CreatedAt: t0.Add(3 * time.Minute)}
	updated, err = st.CreateReply(ctx, b, r3, true)
	if err != nil {
		t.Fatalf("reply3: %v", err)
	}
	if !updated.BumpedAt.Equal(r2.CreatedAt) || updated.ReplyCount != 3 || r3.PostNo != 4 {
		t.Fatalf("reply3 should not bump: %+v post=%+v", updated, r3)
	}
	// bump=false never bumps even under limit.
	r4 := &domain.Post{ThreadID: 1, BodyRaw: "r4", CreatedAt: t0.Add(4 * time.Minute)}
	updated, err = st.CreateReply(ctx, b, r4, false)
	if err != nil || !updated.BumpedAt.Equal(r2.CreatedAt) || r4.PostNo != 5 {
		t.Fatalf("reply4 should not bump: %+v post=%+v err=%v", updated, r4, err)
	}

	// Locked threads reject replies.
	locked := true
	if err := st.SetThreadFlags(ctx, 1, 1, nil, &locked); err != nil {
		t.Fatalf("SetThreadFlags: %v", err)
	}
	if _, err := st.CreateReply(ctx, b, &domain.Post{ThreadID: 1, BodyRaw: "nope"}, true); !errors.Is(err, ErrThreadLocked) {
		t.Fatalf("want ErrThreadLocked, got %v", err)
	}
	if _, err := st.CreateReply(ctx, b, &domain.Post{ThreadID: 999, BodyRaw: "nope"}, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound for missing thread, got %v", err)
	}
	unlocked := false
	if err := st.SetThreadFlags(ctx, 1, 1, nil, &unlocked); err != nil {
		t.Fatalf("unlock: %v", err)
	}

	// Thread B and C overflow MaxActiveThreads=2 -> oldest (A) archived.
	tB := t0.Add(10 * time.Minute)
	thB := &domain.Thread{}
	opB := &domain.Post{BodyRaw: "b op", CreatedAt: tB}
	if archived, err = st.CreateThread(ctx, b, thB, opB); err != nil || len(archived) != 0 {
		t.Fatalf("thread B archived=%v err=%v", archived, err)
	}
	if thB.ID != 6 || opB.PostNo != 6 {
		t.Fatalf("thread B post numbering: thread=%+v op=%+v", thB, opB)
	}
	tC := t0.Add(20 * time.Minute)
	thC := &domain.Thread{}
	opC := &domain.Post{BodyRaw: "c op", CreatedAt: tC}
	archived, err = st.CreateThread(ctx, b, thC, opC)
	if err != nil {
		t.Fatalf("thread C: %v", err)
	}
	if len(archived) != 1 || archived[0] != 1 {
		t.Fatalf("expected thread 1 archived, got %v", archived)
	}
	// Archived thread remains fetchable with all non-deleted posts ascending.
	got, posts, err := st.GetThread(ctx, 1, 1)
	if err != nil {
		t.Fatalf("GetThread archived: %v", err)
	}
	if got.Status != "archived" || len(posts) != 5 || posts[0].PostNo != 1 || posts[4].PostNo != 5 {
		t.Fatalf("archived thread state: %+v posts=%d", got, len(posts))
	}
	if len(got.LastReplies) != 3 || got.LastReplies[0].PostNo != 3 || got.LastReplies[2].PostNo != 5 {
		t.Fatalf("last replies: %+v", got.LastReplies)
	}
	if got.OP == nil || got.OP.PostNo != 1 {
		t.Fatalf("OP missing: %+v", got.OP)
	}

	// Sticky ordering on page.
	sticky := true
	if err := st.SetThreadFlags(ctx, 1, thB.ID, &sticky, nil); err != nil {
		t.Fatalf("sticky: %v", err)
	}
	page, total, err := st.ListThreadsPage(ctx, 1, 1, 10)
	if err != nil || total != 2 || len(page) != 2 {
		t.Fatalf("ListThreadsPage: total=%d len=%d err=%v", total, len(page), err)
	}
	if page[0].ID != thB.ID || page[1].ID != thC.ID {
		t.Fatalf("order wrong: %d, %d", page[0].ID, page[1].ID)
	}

	// ListLatestThreads spans boards, bumped desc.
	b2 := &domain.Board{ID: 2, Slug: "memes", TitleAr: "ميمز", MaxActiveThreads: 5}
	thD := &domain.Thread{}
	opD := &domain.Post{BodyRaw: "d op", CreatedAt: t0.Add(30 * time.Minute)}
	if _, err := st.CreateThread(ctx, b2, thD, opD); err != nil {
		t.Fatalf("thread D: %v", err)
	}
	latest, err := st.ListLatestThreads(ctx, 2)
	if err != nil || len(latest) != 2 {
		t.Fatalf("ListLatestThreads: %d err=%v", len(latest), err)
	}
	if latest[0].ID != thD.ID || latest[0].BoardSlug != "memes" || latest[0].BoardTitle != "ميمز" || latest[0].OP == nil {
		t.Fatalf("latest[0]: %+v", latest[0])
	}
	if latest[1].ID != thC.ID || latest[1].BoardSlug != "dahk" {
		t.Fatalf("latest[1]: %+v", latest[1])
	}
}

func TestMediaRefCountDedup(t *testing.T) {
	ctx := context.Background()
	st := NewMemory()
	m := &domain.Media{BLAKE3: "h1", MimeType: "image/png", SizeBytes: 10}
	got, err := st.UpsertMedia(ctx, m)
	if err != nil || got.RefCount != 1 || got.CreatedAt.IsZero() {
		t.Fatalf("first upsert: %+v err=%v", got, err)
	}
	got, err = st.UpsertMedia(ctx, &domain.Media{BLAKE3: "h1", MimeType: "image/png"})
	if err != nil || got.RefCount != 2 {
		t.Fatalf("second upsert: %+v err=%v", got, err)
	}
	stored, err := st.GetMedia(ctx, "h1")
	if err != nil || stored.RefCount != 2 || stored.SizeBytes != 10 {
		t.Fatalf("GetMedia: %+v err=%v", stored, err)
	}
	if err := st.ReleaseMedia(ctx, "h1"); err != nil {
		t.Fatal(err)
	}
	stored, _ = st.GetMedia(ctx, "h1")
	if stored.RefCount != 1 {
		t.Fatalf("after release: %+v", stored)
	}
	if err := st.ReleaseMedia(ctx, "h1"); err != nil {
		t.Fatal(err)
	}
	stored, _ = st.GetMedia(ctx, "h1")
	if stored.RefCount != 0 {
		t.Fatalf("after second release: %+v", stored)
	}
	if _, err := st.GetMedia(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	stats, _ := st.GetStats(ctx)
	if stats.ImagesTotal != 0 {
		t.Fatalf("ImagesTotal should be 0, got %d", stats.ImagesTotal)
	}
}

func TestDeletePostAndFile(t *testing.T) {
	ctx := context.Background()
	st := NewMemory()
	b := testBoard()
	b.MaxActiveThreads = 10
	if _, err := st.UpsertMedia(ctx, &domain.Media{BLAKE3: "h1"}); err != nil {
		t.Fatal(err)
	}
	th := &domain.Thread{}
	op := &domain.Post{BodyRaw: "op", MediaHash: "h1", OriginalFilename: "a.png"}
	if _, err := st.CreateThread(ctx, b, th, op); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertMedia(ctx, &domain.Media{BLAKE3: "h1"}); err != nil {
		t.Fatal(err)
	}
	r := &domain.Post{ThreadID: th.ID, BodyRaw: "reply", MediaHash: "h1", PosterID: "p1"}
	updated, err := st.CreateReply(ctx, b, r, true)
	if err != nil || updated.ImageCount != 2 {
		t.Fatalf("reply: %+v err=%v", updated, err)
	}

	// Media is attached to fetched posts.
	gotPost, err := st.GetPost(ctx, b.ID, r.PostNo)
	if err != nil || gotPost.Media == nil || gotPost.Media.BLAKE3 != "h1" {
		t.Fatalf("GetPost media: %+v err=%v", gotPost, err)
	}

	// Deleting a reply marks it deleted and releases media ref.
	deleted, err := st.DeletePost(ctx, b.ID, r.PostNo)
	if err != nil || !deleted.IsDeleted {
		t.Fatalf("DeletePost: %+v err=%v", deleted, err)
	}
	m, _ := st.GetMedia(ctx, "h1")
	if m.RefCount != 1 {
		t.Fatalf("refcount after reply delete = %d", m.RefCount)
	}
	_, posts, err := st.GetThread(ctx, b.ID, th.ID)
	if err != nil || len(posts) != 1 {
		t.Fatalf("deleted reply should be excluded: %d err=%v", len(posts), err)
	}
	stats, _ := st.GetStats(ctx)
	if stats.ImagesTotal != 1 || stats.TotalPosts != 1 {
		t.Fatalf("stats after delete: %+v", stats)
	}

	// DeletePostFile clears media fields and releases ref.
	cleared, err := st.DeletePostFile(ctx, b.ID, th.ID)
	if err != nil || cleared.MediaHash != "" || cleared.OriginalFilename != "" {
		t.Fatalf("DeletePostFile: %+v err=%v", cleared, err)
	}
	m, _ = st.GetMedia(ctx, "h1")
	if m.RefCount != 0 {
		t.Fatalf("refcount after file delete = %d", m.RefCount)
	}

	// Deleting the OP prunes the thread.
	th2 := &domain.Thread{}
	op2 := &domain.Post{BodyRaw: "op2"}
	if _, err := st.CreateThread(ctx, b, th2, op2); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeletePost(ctx, b.ID, op2.PostNo); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.GetThread(ctx, b.ID, th2.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pruned thread should be ErrNotFound, got %v", err)
	}
	stats, _ = st.GetStats(ctx)
	if stats.TotalThreads != 1 || stats.TotalPosts != 1 {
		t.Fatalf("stats after prune: %+v", stats)
	}
}

func TestModLogHashChain(t *testing.T) {
	ctx := context.Background()
	st := NewMemory()
	ts := time.Date(2026, 2, 3, 4, 5, 6, 7, time.UTC)
	e1 := &domain.ModLogEntry{CreatedAt: ts, Action: "delete", BoardSlug: "dahk", PostNo: 42, Reason: "spam", StaffTag: "mod#1"}
	if err := st.AddModLog(ctx, e1); err != nil {
		t.Fatal(err)
	}
	if e1.ID != 1 || e1.PrevHash != "" {
		t.Fatalf("entry1: %+v", e1)
	}
	payload1 := "|" + ts.Format(time.RFC3339Nano) + "|delete|dahk|42|spam|mod#1"
	sum1 := sha256.Sum256([]byte(payload1))
	if want := hex.EncodeToString(sum1[:]); e1.Hash != want {
		t.Fatalf("hash1 = %s want %s", e1.Hash, want)
	}
	e2 := &domain.ModLogEntry{CreatedAt: ts.Add(time.Minute), Action: "ban", BoardSlug: "dahk", PostNo: 7, Reason: "raid", StaffTag: "mod#2"}
	if err := st.AddModLog(ctx, e2); err != nil {
		t.Fatal(err)
	}
	if e2.ID != 2 || e2.PrevHash != e1.Hash || e2.Hash == "" {
		t.Fatalf("entry2: %+v", e2)
	}
	payload2 := e1.Hash + "|" + ts.Add(time.Minute).Format(time.RFC3339Nano) + "|ban|dahk|7|raid|mod#2"
	sum2 := sha256.Sum256([]byte(payload2))
	if want := hex.EncodeToString(sum2[:]); e2.Hash != want {
		t.Fatalf("hash2 = %s want %s", e2.Hash, want)
	}
	log, err := st.ListModLog(ctx, 10)
	if err != nil || len(log) != 2 || log[0].ID != 2 || log[1].ID != 1 {
		t.Fatalf("ListModLog: %+v err=%v", log, err)
	}
	log, _ = st.ListModLog(ctx, 1)
	if len(log) != 1 || log[0].ID != 2 {
		t.Fatalf("ListModLog limit: %+v", log)
	}
}

func TestSearch(t *testing.T) {
	ctx := context.Background()
	st := NewMemory()
	b := &domain.Board{ID: 1, Slug: "dahk", TitleAr: "ضحك", BumpLimit: 300, MaxActiveThreads: 10}
	b2 := &domain.Board{ID: 2, Slug: "memes", TitleAr: "Memes", MaxActiveThreads: 10}
	t0 := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	if err := st.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateBoard(ctx, b2); err != nil {
		t.Fatal(err)
	}

	th := &domain.Thread{Subject: "Marrakech"}
	op := &domain.Post{AuthorName: "Yassine", BodyRaw: "Hello <World>\nSalam", CreatedAt: t0}
	if _, err := st.CreateThread(ctx, b, th, op); err != nil {
		t.Fatal(err)
	}
	r := &domain.Post{ThreadID: th.ID, AuthorName: "Anon", BodyRaw: "SALAM again", CreatedAt: t0.Add(time.Minute)}
	if _, err := st.CreateReply(ctx, b, r, true); err != nil {
		t.Fatal(err)
	}
	deleted := &domain.Post{ThreadID: th.ID, BodyRaw: "salam deleted", CreatedAt: t0.Add(2 * time.Minute)}
	if _, err := st.CreateReply(ctx, b, deleted, true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeletePost(ctx, b.ID, deleted.PostNo); err != nil {
		t.Fatal(err)
	}
	th2 := &domain.Thread{}
	op2 := &domain.Post{BodyRaw: "salam other board", CreatedAt: t0.Add(3 * time.Minute)}
	if _, err := st.CreateThread(ctx, b2, th2, op2); err != nil {
		t.Fatal(err)
	}

	res, err := st.Search(ctx, "", "salam", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 3 {
		t.Fatalf("expected 3 matches (deleted skipped), got %d: %+v", len(res), res)
	}
	// Newest first.
	if res[0].PostNo != op2.PostNo || res[0].BoardSlug != "memes" || res[0].BoardTitle != "Memes" {
		t.Fatalf("res[0]: %+v", res[0])
	}
	if res[1].PostNo != r.PostNo || res[1].BoardSlug != "dahk" || res[1].ThreadID != th.ID || res[1].Author != "Anon" {
		t.Fatalf("res[1]: %+v", res[1])
	}
	if res[2].PostNo != 1 {
		t.Fatalf("res[2]: %+v", res[2])
	}
	if !strings.Contains(res[1].BodyHTML, "SALAM") {
		t.Fatalf("body html: %q", res[1].BodyHTML)
	}

	// Board filter.
	res, _ = st.Search(ctx, "memes", "salam", 10)
	if len(res) != 1 || res[0].BoardSlug != "memes" {
		t.Fatalf("board filter: %+v", res)
	}

	// HTML escaping + newline -> <br>, subject match.
	res, _ = st.Search(ctx, "", "HELLO", 10)
	if len(res) != 1 || res[0].BodyHTML != "Hello &lt;World&gt;<br>Salam" {
		t.Fatalf("html escape: %+v", res)
	}
	res, _ = st.Search(ctx, "", "marrakech", 10)
	if len(res) != 1 || res[0].PostNo != 1 {
		t.Fatalf("subject match: %+v", res)
	}
	res, _ = st.Search(ctx, "", "yassine", 10)
	if len(res) != 1 {
		t.Fatalf("author match: %+v", res)
	}
	if res, err := st.Search(ctx, "", "   ", 10); err != nil || res != nil {
		t.Fatalf("empty query: %+v err=%v", res, err)
	}
	res, _ = st.Search(ctx, "", "salam", 1)
	if len(res) != 1 {
		t.Fatalf("limit: %+v", res)
	}
}

func TestReports(t *testing.T) {
	ctx := context.Background()
	st := NewMemory()
	t1 := time.Date(2026, 4, 1, 8, 0, 0, 0, time.UTC)
	r1 := &domain.Report{BoardID: 1, PostNo: 5, ThreadID: 1, Category: "spam", Reason: "ads", CreatedAt: t1}
	r2 := &domain.Report{BoardID: 1, PostNo: 6, ThreadID: 1, Category: "abuse", Reason: "rude", CreatedAt: t1.Add(time.Minute)}
	if err := st.CreateReport(ctx, r1); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateReport(ctx, r2); err != nil {
		t.Fatal(err)
	}
	if r1.ID == 0 || r2.ID == 0 || r1.ID == r2.ID || r1.Status != "open" || r2.Status != "open" {
		t.Fatalf("reports not initialized: %+v %+v", r1, r2)
	}
	list, err := st.ListReports(ctx, "", 10)
	if err != nil || len(list) != 2 || list[0].ID != r2.ID || list[1].ID != r1.ID {
		t.Fatalf("ListReports: %+v err=%v", list, err)
	}
	list, _ = st.ListReports(ctx, "open", 1)
	if len(list) != 1 || list[0].ID != r2.ID {
		t.Fatalf("ListReports limit: %+v", list)
	}
	if err := st.ResolveReport(ctx, r1.ID); err != nil {
		t.Fatal(err)
	}
	resolved, _ := st.ListReports(ctx, "resolved", 10)
	if len(resolved) != 1 || resolved[0].ID != r1.ID || resolved[0].Status != "resolved" || resolved[0].ResolvedAt == nil {
		t.Fatalf("resolved reports: %+v", resolved)
	}
	open, _ := st.ListReports(ctx, "open", 10)
	if len(open) != 1 || open[0].ID != r2.ID {
		t.Fatalf("open reports: %+v", open)
	}
	if err := st.ResolveReport(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestMembersStaffBansAndStats(t *testing.T) {
	ctx := context.Background()
	st := NewMemory()

	// Members: upsert creates then updates same subject.
	m := &domain.Member{Subject: "sub-1", Handle: "simo", DisplayName: "Simo"}
	if err := st.UpsertMember(ctx, m); err != nil {
		t.Fatal(err)
	}
	if m.ID == 0 || m.CreatedAt.IsZero() {
		t.Fatalf("member not initialized: %+v", m)
	}
	firstID := m.ID
	upd := &domain.Member{Subject: "sub-1", Handle: "simo2", DisplayName: "Simo B"}
	if err := st.UpsertMember(ctx, upd); err != nil {
		t.Fatal(err)
	}
	gotM, err := st.GetMemberBySubject(ctx, "sub-1")
	if err != nil || gotM.ID != firstID || gotM.Handle != "simo2" || gotM.DisplayName != "Simo B" {
		t.Fatalf("GetMemberBySubject: %+v err=%v", gotM, err)
	}
	if _, err := st.GetMemberBySubject(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}

	// Staff: unique username case-insensitive.
	if err := st.CreateStaff(ctx, &domain.StaffUser{Username: "Mod", Role: "mod", PasswordHash: "x"}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateStaff(ctx, &domain.StaffUser{Username: "mod", Role: "mod"}); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("want ErrAlreadyExists, got %v", err)
	}
	gotS, err := st.GetStaffByUsername(ctx, "MOD")
	if err != nil || gotS.Role != "mod" || gotS.PasswordHash != "x" {
		t.Fatalf("GetStaffByUsername: %+v err=%v", gotS, err)
	}
	if n, _ := st.CountStaff(ctx); n != 1 {
		t.Fatalf("CountStaff = %d", n)
	}

	// Bans: global and board-scoped, expiry respected.
	now := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	if err := st.CreateBan(ctx, &domain.Ban{TokenHash: "tok", BoardSlug: "", Reason: "global", ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateBan(ctx, &domain.Ban{TokenHash: "tok", BoardSlug: "memes", Reason: "board", ExpiresAt: now.Add(2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateBan(ctx, &domain.Ban{TokenHash: "old", BoardSlug: "", Reason: "expired", ExpiresAt: now.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if ban, err := st.FindBan(ctx, "tok", "dahk", now); err != nil || ban.Reason != "global" {
		t.Fatalf("global ban: %+v err=%v", ban, err)
	}
	if ban, err := st.FindBan(ctx, "tok", "memes", now); err != nil || ban.Reason != "global" {
		t.Fatalf("first matching ban: %+v err=%v", ban, err)
	}
	if _, err := st.FindBan(ctx, "old", "dahk", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired ban should be ErrNotFound, got %v", err)
	}
	if _, err := st.FindBan(ctx, "tok", "memes", now.Add(90*time.Minute)); err != nil {
		t.Fatalf("board ban still active: %v", err)
	}

	// Stats & views & prune.
	b := &domain.Board{ID: 1, Slug: "dahk", TitleAr: "ضحك", MaxActiveThreads: 10}
	if err := st.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateBoard(ctx, &domain.Board{Slug: "dahk"}); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("duplicate slug should fail, got %v", err)
	}
	old := time.Now().UTC().Add(-48 * time.Hour)
	th := &domain.Thread{}
	op := &domain.Post{BodyRaw: "op", PosterID: "p1", CreatedAt: old}
	if _, err := st.CreateThread(ctx, b, th, op); err != nil {
		t.Fatal(err)
	}
	th2 := &domain.Thread{}
	op2 := &domain.Post{BodyRaw: "op2", PosterID: "p2"}
	if _, err := st.CreateThread(ctx, b, th2, op2); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateReply(ctx, b, &domain.Post{ThreadID: th2.ID, BodyRaw: "r", PosterID: "p1"}, true); err != nil {
		t.Fatal(err)
	}
	if err := st.IncrementThreadViews(ctx, b.ID, th2.ID, 5); err != nil {
		t.Fatal(err)
	}
	stats, err := st.GetStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.PostsToday != 2 || stats.ActivePeople != 2 || stats.TotalThreads != 2 || stats.TotalPosts != 3 {
		t.Fatalf("stats: %+v", stats)
	}
	pruned, err := st.PruneExpiredThreads(ctx, time.Now().UTC().Add(-24*time.Hour))
	if err != nil || len(pruned) != 1 || pruned[0] != th.ID {
		t.Fatalf("PruneExpiredThreads: %v err=%v", pruned, err)
	}
	if _, _, err := st.GetThread(ctx, b.ID, th.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pruned thread should be ErrNotFound, got %v", err)
	}
	archived, err := st.ArchiveOldestThreads(ctx, b.ID, 0)
	if err != nil || len(archived) != 1 || archived[0] != th2.ID {
		t.Fatalf("ArchiveOldestThreads: %v err=%v", archived, err)
	}
	catalog, _ := st.ListCatalog(ctx, b.ID)
	if len(catalog) != 0 {
		t.Fatalf("catalog should be empty: %+v", catalog)
	}
	if err := st.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	st.Close()
}
