package web

import (
	"fmt"
	"html/template"
	"strconv"
	"strings"
	"time"

	"github.com/PoorDoomer/Rani/internal/domain"
	"github.com/PoorDoomer/Rani/internal/markup"
)

func formatInt(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	var out strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(c)
	}
	if neg {
		return "-" + out.String()
	}
	return out.String()
}

func timeAgo(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	if d < time.Minute {
		return "دابا"
	}
	if d < time.Hour {
		return fmt.Sprintf("منذ %d د", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("منذ %d س", int(d.Hours()))
	}
	if d < 48*time.Hour {
		return "أمس"
	}
	if d < 7*24*time.Hour {
		return fmt.Sprintf("منذ %d أيام", int(d.Hours()/24))
	}
	return t.Local().Format("2006-01-02")
}

func (s *Server) boardViews(bs []domain.Board) []BoardView {
	// Put the flagship /b/ board first in navigation, then keep the rest stable.
	for i := 0; i < len(bs); i++ {
		if bs[i].Slug == "b" {
			b := bs[i]
			copy(bs[1:i+1], bs[0:i])
			bs[0] = b
			break
		}
	}
	out := make([]BoardView, 0, len(bs))
	for _, b := range bs {
		out = append(out, BoardView{
			Slug: b.Slug, TitleAr: b.TitleAr, DescriptionAr: b.DescriptionAr, DefaultAnon: b.DefaultAnon,
			ActiveThreadCount: b.ActiveThreadCount, PostCount: b.PostCount, IsNSFW: b.IsNSFW,
			EnablePosterID: b.EnablePosterID, ImageRequiredOP: b.ImageRequiredOP,
		})
	}
	return out
}

func (s *Server) boardView(b domain.Board) BoardView {
	return BoardView{
		Slug: b.Slug, TitleAr: b.TitleAr, DescriptionAr: b.DescriptionAr, DefaultAnon: b.DefaultAnon,
		ActiveThreadCount: b.ActiveThreadCount, PostCount: b.PostCount, IsNSFW: b.IsNSFW,
		EnablePosterID: b.EnablePosterID, ImageRequiredOP: b.ImageRequiredOP,
	}
}

func (s *Server) statsView(st domain.Stats) StatsView {
	return StatsView{
		ImagesTotal: st.ImagesTotal, PostsToday: st.PostsToday, ActivePeople: st.ActivePeople,
		TotalThreads: st.TotalThreads, TotalPosts: st.TotalPosts, OnlineNow: st.OnlineNow,
		ImagesTotalFmt: formatInt(st.ImagesTotal), PostsTodayFmt: formatInt(st.PostsToday),
		ActivePeopleFmt: formatInt(st.ActivePeople),
	}
}

func (s *Server) mediaView(m *domain.Media) *MediaView {
	if m == nil || m.BLAKE3 == "" {
		return nil
	}
	size := fmt.Sprintf("%d KB", (m.SizeBytes+1023)/1024)
	if m.SizeBytes >= 1024*1024 {
		size = fmt.Sprintf("%.1f MB", float64(m.SizeBytes)/(1024*1024))
	}
	return &MediaView{
		Hash: m.BLAKE3, FullURL: "/media/f/" + m.BLAKE3, ThumbURL: "/media/t/" + m.BLAKE3,
		Width: m.Width, Height: m.Height, ThumbWidth: m.ThumbWidth, ThumbHeight: m.ThumbHeight,
		SizeBytes: m.SizeBytes, SizeText: size, Dimensions: fmt.Sprintf("%d×%d", m.Width, m.Height),
		IsVideo: strings.HasPrefix(m.MimeType, "video/"),
	}
}

func (s *Server) postView(p domain.Post, boardSlug string, canDelete bool) PostView {
	pv := PostView{
		PostNo: p.PostNo, ThreadID: p.ThreadID, BoardSlug: boardSlug, IsOP: p.IsOP,
		AuthorName: p.AuthorName, Tripcode: p.Tripcode, VerifiedHandle: p.VerifiedHandle,
		PosterID: p.PosterID, BodyHTML: template.HTML(p.BodyHTML), OriginalFilename: p.OriginalFilename, Subject: "",
		TimeAgo: timeAgo(p.CreatedAt), CreatedAt: p.CreatedAt,
		Media: s.mediaView(p.Media), IsSpoilerImg: p.IsSpoilerImg, IsDeleted: p.IsDeleted,
		CanDelete: canDelete,
	}
	if pv.AuthorName == "" {
		pv.AuthorName = "Charmol"
	}
	return pv
}

func (s *Server) threadView(t domain.Thread) ThreadView {
	tv := ThreadView{
		ID: t.ID, BoardSlug: t.BoardSlug, BoardTitle: t.BoardTitle, Subject: t.Subject,
		ReplyCount: t.ReplyCount, ImageCount: t.ImageCount, ViewCount: t.ViewCount,
		IsSticky: t.IsSticky, IsLocked: t.IsLocked, CreatedAt: t.CreatedAt, BumpedAt: t.BumpedAt,
	}
	if t.OP != nil {
		op := s.postView(*t.OP, t.BoardSlug, false)
		op.Subject = t.Subject
		tv.OP = op
		if tv.Subject == "" {
			tv.Subject = t.Subject
		}
	}
	for _, r := range t.LastReplies {
		tv.LastReplies = append(tv.LastReplies, s.postView(r, t.BoardSlug, false))
	}
	return tv
}

func (s *Server) boardFromDomain(b domain.Board) BoardView {
	return s.boardView(b)
}

// extractQuotes returns referenced post numbers in a raw body.
func extractQuotes(raw string) []int64 {
	var out []int64
	for i := 0; i+1 < len(raw); i++ {
		if raw[i] == '>' && raw[i+1] == '>' {
			j := i + 2
			k := j
			for k < len(raw) && raw[k] >= '0' && raw[k] <= '9' && k-j < 12 {
				k++
			}
			if k > j {
				if n, err := strconv.ParseInt(raw[j:k], 10, 64); err == nil && n > 0 {
					out = append(out, n)
				}
				i = k - 1
			}
		}
	}
	return out
}

// buildBacklinks maps target post number -> reply post numbers.
func buildBacklinks(posts []domain.Post) map[int64][]int64 {
	seen := map[[2]int64]bool{}
	out := map[int64][]int64{}
	all := map[int64]bool{}
	for _, p := range posts {
		all[p.PostNo] = true
	}
	for _, p := range posts {
		for _, target := range extractQuotes(p.BodyRaw) {
			if !all[target] {
				continue
			}
			key := [2]int64{target, p.PostNo}
			if seen[key] {
				continue
			}
			seen[key] = true
			out[target] = append(out[target], p.PostNo)
		}
	}
	return out
}

func plainExcerpt(raw string, max int) string {
	s := markup.Plain(markup.Render(raw))
	r := []rune(s)
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}
