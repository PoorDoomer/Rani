package web

import (
	"net/http"
	"strconv"
	"time"

	"github.com/PoorDoomer/Rani/internal/domain"
)

// renderBoardError renders the board/catalog with preserved form fields and a
// 422 status so visitors never lose what they typed on validation errors.
func (s *Server) renderBoardError(w http.ResponseWriter, r *http.Request, board *domain.Board, slug string, catalog bool, subject, name, body, msg string) {
	ctx := r.Context()
	csrf := s.csrfFor(w, r)
	b := s.viewBase(s.buildBase(w, r, csrf), board.TitleAr+" — RANI", board.DescriptionAr)
	b.ActiveBoard = slug
	data := BoardData{baseData: b, Board: s.boardView(*board), PostAction: "/" + slug + "/threads",
		Page: 1, TotalPages: 1, Catalog: catalog, FormSubject: subject, FormName: name, FormBody: body, FormError: msg}
	if catalog {
		threads, _ := s.store.ListCatalog(ctx, board.ID)
		for _, t := range threads {
			t.BoardSlug, t.BoardTitle = board.Slug, board.TitleAr
			data.Threads = append(data.Threads, s.threadView(t))
		}
	} else {
		const perPage = 10
		threads, total, _ := s.store.ListThreadsPage(ctx, board.ID, 1, perPage)
		data.TotalPages = (total + perPage - 1) / perPage
		if data.TotalPages < 1 {
			data.TotalPages = cohortMin1(data.TotalPages)
		}
		for _, t := range threads {
			t.BoardSlug, t.BoardTitle = board.Slug, board.TitleAr
			data.Threads = append(data.Threads, s.threadView(t))
		}
	}
	s.fillFormTokens(&data.PowChallenge, &data.PowDifficulty, &data.PowExpires, &data.PowSig, &data.CaptchaToken, &data.CaptchaQuestion, time.Now())
	page := "board"
	if catalog {
		page = "catalog"
	}
	s.renderTemplateStatus(w, r, http.StatusUnprocessableEntity, page, data)
}

func cohortMin1(n int) int {
	if n < 1 {
		return 1
	}
	return n
}

// renderThreadError renders a thread page with the reply form preserved.
func (s *Server) renderThreadError(w http.ResponseWriter, r *http.Request, board *domain.Board, id int64, name, body, msg string) {
	ctx := r.Context()
	thread, posts, err := s.store.GetThread(ctx, board.ID, id)
	if err != nil || len(posts) == 0 {
		s.renderError(w, r, http.StatusNotFound, "الموضوع ما كاينش")
		return
	}
	csrf := s.csrfFor(w, r)
	thread.BoardSlug, thread.BoardTitle = board.Slug, board.TitleAr
	title := thread.Subject
	if title == "" {
		title = "موضوع رقم " + strconv.FormatInt(id, 10)
	}
	b := s.viewBase(s.buildBase(w, r, csrf), title+" — "+board.TitleAr+" — RANI", "موضوع في "+board.TitleAr)
	b.ActiveBoard = board.Slug
	b.Narrow = true
	data := ThreadData{baseData: b, Board: s.boardView(*board), Thread: s.threadView(*thread),
		Backlinks: buildBacklinks(posts), PostAction: "/" + board.Slug + "/thread/" + strconv.FormatInt(id, 10) + "/reply",
		FormName: name, FormBody: body, ReplyError: msg}
	for i := range posts {
		p := posts[i]
		if p.IsOP {
			continue
		}
		data.Posts = append(data.Posts, s.postView(p, board.Slug, false))
	}
	data.RepliesHTML = s.renderReplies(posts, board.Slug, data.Backlinks, csrf, r)
	s.fillFormTokens(&data.PowChallenge, &data.PowDifficulty, &data.PowExpires, &data.PowSig, &data.CaptchaToken, &data.CaptchaQuestion, time.Now())
	s.renderTemplateStatus(w, r, http.StatusUnprocessableEntity, "thread", data)
}
