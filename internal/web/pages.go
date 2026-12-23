package web

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PoorDoomer/Rani/internal/domain"
	"github.com/PoorDoomer/Rani/internal/markup"
	"github.com/PoorDoomer/Rani/internal/store"
)

var slugRe = regexp.MustCompile(`^[a-z0-9]{1,16}$`)

func (s *Server) loadBoard(ctx context.Context, slug string) (*domain.Board, error) {
	if !slugRe.MatchString(slug) {
		return nil, store.ErrNotFound
	}
	b, err := s.store.GetBoardBySlug(ctx, slug)
	if err != nil || b == nil {
		return nil, store.ErrNotFound
	}
	return b, nil
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	s.serveCached(w, r, "home", "home", func(csrf string) (any, error) {
		b := s.viewBase(s.buildBase(w, r, csrf), "RANI :: صور ، ضحَك ، و كلام زوين !",
			"RANI — صورة بورد مغربي حر و مجهول: هدر بحرية، شارك الصور و الميمز بلا تسجيل.")
		data := HomeData{baseData: b, WelcomeTitle: "مرحبا بك في RANI !",
			WelcomeSub: "كلشي هنا Charmol — هدر بحرية، شارك صورك و الميمز ديالك بلا تسجيل و بلا حساب. القوانين قليلة و الكلام حر.",
			WelcomeCTA: "دخل و بدا النقاش دابا!"}
		threads, err := s.store.ListLatestThreads(r.Context(), 12)
		if err != nil {
			return nil, err
		}
		for _, t := range threads {
			data.Threads = append(data.Threads, s.threadView(t))
		}
		return data, nil
	})
}

func (s *Server) handleBoard(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	key := fmt.Sprintf("board:%s:%d", slug, page)
	s.serveCached(w, r, key, "board", func(csrf string) (any, error) {
		board, err := s.loadBoard(r.Context(), slug)
		if err != nil {
			return nil, err
		}
		bv := s.boardView(*board)
		b := s.viewBase(s.buildBase(w, r, csrf), board.TitleAr+" — RANI", "بورد "+board.TitleAr+" على RANI")
		b.ActiveBoard = slug
		const perPage = 10
		threads, total, err := s.store.ListThreadsPage(r.Context(), board.ID, page, perPage)
		if err != nil {
			return nil, err
		}
		data := BoardData{baseData: b, Board: bv, Page: page, PostAction: "/" + slug + "/threads"}
		data.TotalPages = (total + perPage - 1) / perPage
		if data.TotalPages < 1 {
			data.TotalPages = 1
		}
		if page > 1 {
			data.PrevURL = fmt.Sprintf("/%s/?page=%d", slug, page-1)
		}
		if page < data.TotalPages {
			data.NextURL = fmt.Sprintf("/%s/?page=%d", slug, page+1)
		}
		for _, t := range threads {
			t.BoardSlug, t.BoardTitle = board.Slug, board.TitleAr
			data.Threads = append(data.Threads, s.threadView(t))
		}
		s.fillFormFields(csrf == CSRFPlaceholder, &data.PowChallenge, &data.PowDifficulty, &data.PowExpires, &data.PowSig, &data.CaptchaToken, &data.CaptchaQuestion, time.Now())
		return data, nil
	})
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	s.serveCached(w, r, "catalog:"+slug, "catalog", func(csrf string) (any, error) {
		board, err := s.loadBoard(r.Context(), slug)
		if err != nil {
			return nil, err
		}
		threads, err := s.store.ListCatalog(r.Context(), board.ID)
		if err != nil {
			return nil, err
		}
		b := s.viewBase(s.buildBase(w, r, csrf), "الكتالوج — "+board.TitleAr+" — RANI", "كتالوج مواضيع "+board.TitleAr)
		b.ActiveBoard = slug
		data := BoardData{baseData: b, Board: s.boardView(*board), Catalog: true, PostAction: "/" + slug + "/threads", Page: 1, TotalPages: 1}
		for _, t := range threads {
			t.BoardSlug, t.BoardTitle = board.Slug, board.TitleAr
			data.Threads = append(data.Threads, s.threadView(t))
		}
		s.fillFormFields(csrf == CSRFPlaceholder, &data.PowChallenge, &data.PowDifficulty, &data.PowExpires, &data.PowSig, &data.CaptchaToken, &data.CaptchaQuestion, time.Now())
		return data, nil
	})
}

func (s *Server) handleThread(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.renderError(w, r, http.StatusNotFound, "الموضوع ما كاينش")
		return
	}
	key := fmt.Sprintf("thread:%s:%d", slug, id)
	s.serveCached(w, r, key, "thread", func(csrf string) (any, error) {
		board, err := s.loadBoard(r.Context(), slug)
		if err != nil {
			return nil, err
		}
		thread, posts, err := s.store.GetThread(r.Context(), board.ID, id)
		if err != nil || len(posts) == 0 {
			return nil, store.ErrNotFound
		}
		_ = s.store.IncrementThreadViews(r.Context(), board.ID, id, 1)
		thread.BoardSlug, thread.BoardTitle = board.Slug, board.TitleAr
		title := thread.Subject
		if title == "" {
			title = "موضوع رقم " + strconv.FormatInt(id, 10)
		}
		b := s.viewBase(s.buildBase(w, r, csrf), title+" — "+board.TitleAr+" — RANI", "موضوع في "+board.TitleAr)
		b.ActiveBoard = slug
		b.Narrow = true
		data := ThreadData{baseData: b, Board: s.boardView(*board), Thread: s.threadView(*thread),
			Backlinks: buildBacklinks(posts), PostAction: fmt.Sprintf("/%s/thread/%d/reply", slug, id)}
		if data.Thread.OP.Media != nil {
			data.Meta.OGImage = s.baseURL() + data.Thread.OP.Media.FullURL
		}
		data.Meta.OGType = "article"
		if desc := markup.Plain(string(data.Thread.OP.BodyHTML)); desc != "" {
			r := []rune(desc)
			if len(r) > 160 {
				desc = string(r[:160]) + "…"
			}
			data.Meta.Description = desc
		}
		for i := range posts {
			p := posts[i]
			deleteToken := s.cookie(r, "rani_del_"+strconv.FormatInt(p.PostNo, 10))
			can := p.DeleteTokenHash != nil && deleteToken != "" && verifyDelete(deleteToken, p.DeleteTokenHash)
			if p.IsOP {
				data.Thread.OP.CanDelete = can
				continue
			}
			data.Posts = append(data.Posts, s.postView(p, slug, can))
		}
		data.RepliesHTML = s.renderReplies(posts, slug, data.Backlinks, csrf, r)
		s.fillFormFields(csrf == CSRFPlaceholder, &data.PowChallenge, &data.PowDifficulty, &data.PowExpires, &data.PowSig, &data.CaptchaToken, &data.CaptchaQuestion, time.Now())
		return data, nil
	})
}

func (s *Server) handleRules(w http.ResponseWriter, r *http.Request) {
	s.serveCached(w, r, "rules", "rules", func(csrf string) (any, error) {
		b := s.viewBase(s.buildBase(w, r, csrf), "القوانين - RANI", "قوانين RANI: حرية التعبير أولا، مع خطوط حمراء واضحة.")
		return RulesData{baseData: b}, nil
	})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	boardSlug := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("board")))
	// Search results are always rendered fresh (query strings vary widely).
	csrf := s.csrfFor(w, r)
	b := s.viewBase(s.buildBase(w, r, csrf), "قلّب - RANI", "قلّب في مواضيع RANI")
	data := SearchData{baseData: b, Query: q, BoardSlug: boardSlug}
	if q != "" {
		limit := 30
		seen := map[string]bool{}
		for _, variant := range markup.SearchVariants(q) {
			results, err := s.store.Search(r.Context(), boardSlug, variant, limit)
			if err != nil {
				continue
			}
			for _, res := range results {
				key := fmt.Sprintf("%s:%d", res.BoardSlug, res.PostNo)
				if seen[key] || len(data.Results) >= limit {
					continue
				}
				seen[key] = true
				data.Results = append(data.Results, SearchResultView{
					BoardSlug: res.BoardSlug, BoardTitle: res.BoardTitle, ThreadID: res.ThreadID,
					PostNo: res.PostNo, Author: res.Author, BodyHTML: template.HTML(res.BodyHTML), TimeAgo: timeAgo(res.CreatedAt),
				})
			}
		}
	}
	s.renderTemplate(w, r, "search", data)
}

func (s *Server) handleModlog(w http.ResponseWriter, r *http.Request) {
	s.serveCached(w, r, "modlog", "modlog", func(csrf string) (any, error) {
		b := s.viewBase(s.buildBase(w, r, csrf), "سجل الإشراف - RANI", "سجل الإشراف العمومي و الشفاف")
		entries, err := s.store.ListModLog(r.Context(), 200)
		if err != nil {
			return nil, err
		}
		data := ModLogData{baseData: b}
		for _, e := range entries {
			data.Entries = append(data.Entries, ModLogEntryView{
				CreatedAtText: e.CreatedAt.UTC().Format("2006-01-02 15:04"), Action: e.Action,
				BoardSlug: e.BoardSlug, PostNo: e.PostNo, Reason: e.Reason, StaffTag: e.StaffTag, Hash: e.Hash,
			})
		}
		return data, nil
	})
}

func isNotFound(err error) bool { return errors.Is(err, store.ErrNotFound) }
