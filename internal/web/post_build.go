package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/PoorDoomer/Rani/internal/domain"
	"github.com/PoorDoomer/Rani/internal/identity"
	"github.com/PoorDoomer/Rani/internal/markup"
	"github.com/PoorDoomer/Rani/internal/media"
)

func parseInt64(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

func cleanText(raw string, max int) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.TrimSpace(raw) {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			continue
		}
		if n >= max {
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

func (s *Server) parsePostForm(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MediaMaxBytes+4<<20)
	return r.ParseMultipartForm(4 << 20)
}

func mediaErrorMessage(err error) string {
	switch {
	case errors.Is(err, media.ErrTooLarge):
		return "الصورة كبيرة بزاف (الحد الأقصى 8 ميغا)."
	case errors.Is(err, media.ErrUnsupportedType):
		return "هاد النوع ديال الملف ماشي مقبول. غير JPG / PNG / WebP / GIF."
	case errors.Is(err, media.ErrTooManyPixels):
		return "الصورة فيها بزاف ديال البيكسلات."
	case errors.Is(err, media.ErrInvalidImage):
		return "الصورة خايبا ولا فيها مشكل."
	case errors.Is(err, media.ErrTooManyFrames):
		return "الصورة المتحركة فيها بزاف ديال الفريمات (الحد 300)."
	case errors.Is(err, media.ErrAnimationTooLong):
		return "الصورة المتحركة طويلة بزاف (الحد 15 ثانية)."
	default:
		return "ما قدرناش ناخدو الصورة. عاود جرب."
	}
}

// buildPost validates and builds an anonymous post, ingesting any upload.
func (s *Server) buildPost(ctx context.Context, board *domain.Board, r *http.Request, threadID int64, isOP bool) (*domain.Post, string, error) {
	in := identity.ParseTripcodeInput(cleanText(r.FormValue("name"), 48), board.DefaultAnon)
	body := cleanText(r.FormValue("comment"), 8000)
	subject := ""
	if isOP {
		subject = cleanText(r.FormValue("subject"), 120)
	}
	post := &domain.Post{
		BoardID: board.ID, ThreadID: threadID, IsOP: isOP, AuthorName: in.Name,
		Tripcode:    s.identity.Tripcode(in),
		IPTokenHash: []byte(s.blindToken(r)), IPTokenEpoch: int16(time.Now().UTC().YearDay()),
	}
	token := identity.NewDeleteToken()
	post.DeleteTokenHash = identity.HashDeleteToken(token)

	if board.EnablePosterID && threadID > 0 {
		daily := []byte(hmacHex([]byte(s.cfg.BoardDailyKey), "posterid", board.Slug, time.Now().UTC().Format("2006-01-02")))
		post.PosterID = identity.ThreadPosterID(daily, threadID, post.IPTokenHash)
	}

	file, fh, ferr := r.FormFile("file")
	if ferr == nil {
		defer file.Close()
		res, err := s.media.Ingest(ctx, file, fh.Filename, fh.Size)
		if err != nil {
			return nil, "", errors.New(mediaErrorMessage(err))
		}
		stored, err := s.store.UpsertMedia(ctx, &res.Media)
		if err != nil {
			return nil, "", errors.New("ما قدرناش نخزنو الصورة.")
		}
		post.MediaHash = stored.BLAKE3
		post.OriginalFilename = res.OriginalFilename
		post.IsSpoilerImg = r.FormValue("spoiler") != ""
	} else if isOP && board.ImageRequiredOP {
		return nil, "", errors.New("هاد البورد كيطلب صورة مع الموضوع.")
	}

	if body == "" && post.MediaHash == "" && subject == "" {
		return nil, "", errors.New("خاصك تكتب شي حاجة ولا تحط صورة.")
	}
	post.BodyRaw = body
	post.BodyHTML = markup.Render(body)
	return post, token, nil
}

// subjectFor returns the cleaned subject for a new thread (empty for replies).
func subjectFor(r *http.Request, isOP bool) string {
	if !isOP {
		return ""
	}
	return cleanText(r.FormValue("subject"), 120)
}
