package media

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"strings"
	"testing"

	"github.com/zeebo/blake3"
)

func makeTestGIF(t *testing.T, frames, w, h, delayCs int) []byte {
	t.Helper()
	pal := color.Palette{
		color.NRGBA{R: 255, G: 0, B: 0, A: 255},
		color.NRGBA{R: 0, G: 0, B: 255, A: 255},
		color.NRGBA{R: 0, G: 255, B: 0, A: 255},
	}
	g := &gif.GIF{LoopCount: 3}
	for i := 0; i < frames; i++ {
		fr := image.NewPaletted(image.Rect(0, 0, w, h), pal)
		for j := range fr.Pix {
			fr.Pix[j] = uint8((j + i) % len(pal))
		}
		g.Image = append(g.Image, fr)
		g.Delay = append(g.Delay, delayCs)
		g.Disposal = append(g.Disposal, gif.DisposalBackground)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("encode test gif: %v", err)
	}
	return buf.Bytes()
}

// injectGIFCommentAndTrailer inserts a comment extension before the trailer
// and appends a trailing payload after it.
func injectGIFCommentAndTrailer(t *testing.T, raw []byte, comment, payload string) []byte {
	t.Helper()
	if len(raw) == 0 || raw[len(raw)-1] != 0x3B {
		t.Fatalf("gif missing trailer")
	}
	var out bytes.Buffer
	out.Write(raw[:len(raw)-1])
	out.Write([]byte{0x21, 0xFE})
	for i := 0; i < len(comment); i += 255 {
		end := i + 255
		if end > len(comment) {
			end = len(comment)
		}
		out.WriteByte(byte(end - i))
		out.WriteString(comment[i:end])
	}
	out.WriteByte(0x00)
	out.WriteByte(0x3B)
	out.WriteString(payload)
	return out.Bytes()
}

func TestIngestAnimatedGIFPreservedSanitized(t *testing.T) {
	const comment = "SECRET-GIF-COMMENT-MARKER"
	const payload = "TRAILING-PAYLOAD-MARKER"
	raw := injectGIFCommentAndTrailer(t, makeTestGIF(t, 2, 40, 30, 7), comment, payload)

	s := newTestService(t)
	res, err := s.Ingest(context.Background(), bytes.NewReader(raw), "anim.gif", int64(len(raw)))
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	m := res.Media
	if m.MimeType != "image/gif" {
		t.Fatalf("MimeType = %q, want image/gif", m.MimeType)
	}
	if !strings.HasSuffix(res.FullRelPath, ".gif") {
		t.Fatalf("FullRelPath = %q, want .gif suffix", res.FullRelPath)
	}
	if res.FullRelPath != FullRelPathForMime("image/gif", m.BLAKE3) || res.FullRelPath != FullRelPathFor("image/gif", m.BLAKE3) {
		t.Fatalf("FullRelPath mismatch: %q", res.FullRelPath)
	}
	if !strings.HasSuffix(res.ThumbRelPath, ".webp") {
		t.Fatalf("ThumbRelPath = %q, want .webp suffix", res.ThumbRelPath)
	}
	if m.Width != 40 || m.Height != 30 {
		t.Fatalf("dims = %dx%d, want 40x30", m.Width, m.Height)
	}
	if m.DurationMs != 140 {
		t.Fatalf("DurationMs = %d, want 140", m.DurationMs)
	}

	fullBytes := readBlob(t, s, res.FullRelPath)
	if m.SizeBytes != len(fullBytes) {
		t.Fatalf("SizeBytes = %d, file has %d", m.SizeBytes, len(fullBytes))
	}
	sum := blake3.Sum256(fullBytes)
	if got := hex.EncodeToString(sum[:]); got != m.BLAKE3 {
		t.Fatalf("BLAKE3 = %q, want hash of sanitized gif %q", m.BLAKE3, got)
	}
	if bytes.Contains(fullBytes, []byte(comment)) || bytes.Contains(fullBytes, []byte(payload)) {
		t.Fatal("sanitized gif still contains comment or trailing payload")
	}

	g, err := gif.DecodeAll(bytes.NewReader(fullBytes))
	if err != nil {
		t.Fatalf("DecodeAll sanitized gif: %v", err)
	}
	if len(g.Image) != 2 {
		t.Fatalf("frame count = %d, want 2", len(g.Image))
	}
	if len(g.Delay) != 2 || g.Delay[0] != 7 || g.Delay[1] != 7 {
		t.Fatalf("delays = %v, want [7 7]", g.Delay)
	}
	if len(g.Disposal) != 2 || g.Disposal[0] != gif.DisposalBackground || g.Disposal[1] != gif.DisposalBackground {
		t.Fatalf("disposals = %v, want background disposal", g.Disposal)
	}
	if g.LoopCount != 3 {
		t.Fatalf("LoopCount = %d, want 3", g.LoopCount)
	}

	thumbBytes := readBlob(t, s, res.ThumbRelPath)
	if string(thumbBytes[:4]) != "RIFF" || string(thumbBytes[8:12]) != "WEBP" {
		t.Fatal("thumbnail is not WebP")
	}
	thumbImg := decodeWebP(t, thumbBytes)
	if got := thumbImg.Bounds().Size(); got.X != 40 || got.Y != 30 {
		t.Fatalf("decoded thumb = %v, want 40x30", got)
	}
}

func TestIngestGIFTooManyFramesRejected(t *testing.T) {
	raw := makeTestGIF(t, maxGIFFrames+1, 2, 2, 1)
	s := newTestService(t)
	_, err := s.Ingest(context.Background(), bytes.NewReader(raw), "many.gif", int64(len(raw)))
	if !errors.Is(err, ErrTooManyFrames) {
		t.Fatalf("got %v, want ErrTooManyFrames", err)
	}
}

func TestIngestGIFTooLongRejected(t *testing.T) {
	raw := makeTestGIF(t, 2, 2, 2, 1000)
	s := newTestService(t)
	_, err := s.Ingest(context.Background(), bytes.NewReader(raw), "long.gif", int64(len(raw)))
	if !errors.Is(err, ErrAnimationTooLong) {
		t.Fatalf("got %v, want ErrAnimationTooLong", err)
	}
}

func TestOpenBlobAllowsGIFPath(t *testing.T) {
	if !validRelPath("full/ab/" + strings.Repeat("a", 64) + ".gif") {
		t.Fatal("expected valid .gif full path")
	}
	if validRelPath("full/ab/" + strings.Repeat("a", 64) + ".gif/../../x") {
		t.Fatal("traversal path accepted")
	}
}
