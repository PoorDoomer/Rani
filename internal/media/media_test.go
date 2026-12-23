package media

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// makeTestPNG builds an RGBA PNG with a horizontal gradient, vertical alpha
// gradient (fully transparent row at the bottom) and arbitrary dimensions.
func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := uint8((x * 255) / max(1, w-1))
			g := uint8((y * 255) / max(1, h-1))
			b := uint8((x + y) % 256)
			a := uint8(255)
			if y >= h/2 {
				a = uint8(255 - ((y - h/2) * 255 / max(1, h-h/2-1)))
			}
			img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: a})
		}
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
	return buf.Bytes()
}

func newTestService(t *testing.T) *Service {
	t.Helper()
	cfg := DefaultConfig(t.TempDir())
	cfg.MaxDimension = 300
	cfg.ThumbMax = 100
	return mustNew(t, cfg)
}

func mustNew(t *testing.T, cfg Config) *Service {
	t.Helper()
	s, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig(`D:\data`)
	if cfg.DataDir != `D:\data` || cfg.MaxImageBytes != 8<<20 || cfg.MaxDimension != 2000 ||
		cfg.ThumbMax != 360 || cfg.MaxPixels != 35_000_000 ||
		cfg.FullQuality != 82 || cfg.ThumbQuality != 75 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if _, err := New(Config{}); err == nil {
		t.Fatal("expected error for empty DataDir")
	}
}

func TestNewCreatesLayout(t *testing.T) {
	dir := t.TempDir()
	s := mustNew(t, DefaultConfig(dir))
	for _, sub := range []string{"media/full", "media/thumb"} {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(sub)))
		if err != nil || !info.IsDir() {
			t.Fatalf("expected dir %s: %v", sub, err)
		}
	}
	if !strings.HasPrefix(s.AbsPath("full/ab/x.webp"), filepath.Join(dir, "media")) {
		t.Fatalf("AbsPath not under media dir: %s", s.AbsPath("full/ab/x.webp"))
	}
}

func TestIngestFullAndThumb(t *testing.T) {
	s := newTestService(t)
	raw := makeTestPNG(t, 640, 320)

	res, err := s.Ingest(context.Background(), bytes.NewReader(raw), `C:\Users\me\Pictures\evil`+"\x00\x1b"+` name.png`, int64(len(raw)))
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}

	m := res.Media
	if len(m.BLAKE3) != 64 {
		t.Fatalf("expected 64-char blake3, got %q", m.BLAKE3)
	}
	if m.MimeType != "image/webp" || m.DurationMs != 0 || m.RefCount != 1 || m.IsBanned {
		t.Fatalf("unexpected media metadata: %+v", m)
	}
	if m.CreatedAt.IsZero() || m.CreatedAt.Location() != time.UTC {
		t.Fatalf("CreatedAt must be UTC now: %v", m.CreatedAt)
	}
	if res.FullRelPath != FullRelPath(m.BLAKE3) || res.ThumbRelPath != ThumbRelPath(m.BLAKE3) {
		t.Fatalf("rel paths mismatch: %q %q", res.FullRelPath, res.ThumbRelPath)
	}
	wantFull := "full/" + m.BLAKE3[:2] + "/" + m.BLAKE3 + ".webp"
	wantThumb := "thumb/" + m.BLAKE3[:2] + "/" + m.BLAKE3 + ".webp"
	if res.FullRelPath != wantFull || res.ThumbRelPath != wantThumb {
		t.Fatalf("rel paths = %q, %q; want %q, %q", res.FullRelPath, res.ThumbRelPath, wantFull, wantThumb)
	}
	if res.OriginalFilename != "evil name.png" {
		t.Fatalf("OriginalFilename = %q", res.OriginalFilename)
	}

	// Full image capped at 300x150, thumbnail capped at 100x50.
	if m.Width != 300 || m.Height != 150 {
		t.Fatalf("full dims = %dx%d, want 300x150", m.Width, m.Height)
	}
	if m.ThumbWidth != 100 || m.ThumbHeight != 50 {
		t.Fatalf("thumb dims = %dx%d, want 100x50", m.ThumbWidth, m.ThumbHeight)
	}
	if m.ThumbWidth >= m.Width || m.ThumbHeight >= m.Height {
		t.Fatalf("thumb %dx%d should be smaller than full %dx%d", m.ThumbWidth, m.ThumbHeight, m.Width, m.Height)
	}

	fullBytes := readBlob(t, s, res.FullRelPath)
	thumbBytes := readBlob(t, s, res.ThumbRelPath)
	if m.SizeBytes != len(fullBytes) {
		t.Fatalf("SizeBytes = %d, file has %d", m.SizeBytes, len(fullBytes))
	}
	if len(thumbBytes) >= len(fullBytes) {
		t.Fatalf("thumb (%d bytes) should be smaller than full (%d bytes)", len(thumbBytes), len(fullBytes))
	}
	// Fresh WebP container, no original PNG signature/trailing payload.
	for _, b := range [][]byte{fullBytes, thumbBytes} {
		if !hasAllowedMagic(b) || string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
			t.Fatalf("output is not WebP")
		}
		if bytes.Contains(b, []byte("\x89PNG\r\n\x1a\n")) {
			t.Fatalf("output still contains PNG bytes")
		}
	}

	// Decode outputs and verify dimensions + that alpha survived.
	fullImg := decodeWebP(t, fullBytes)
	if got := fullImg.Bounds().Size(); got.X != 300 || got.Y != 150 {
		t.Fatalf("decoded full = %v", got)
	}
	if !hasTransparency(fullImg) {
		t.Fatal("expected alpha transparency to be preserved in full webp")
	}
	thumbImg := decodeWebP(t, thumbBytes)
	if got := thumbImg.Bounds().Size(); got.X != 100 || got.Y != 50 {
		t.Fatalf("decoded thumb = %v", got)
	}
	if m.PHash == 0 {
		t.Fatal("expected non-zero dHash for gradient image")
	}
}

func TestIngestIdempotentAndHashStable(t *testing.T) {
	raw := makeTestPNG(t, 400, 200)
	s1 := newTestService(t)
	res1, err := s1.Ingest(context.Background(), bytes.NewReader(raw), "a.png", -1)
	if err != nil {
		t.Fatalf("first ingest: %v", err)
	}
	fullPath := s1.AbsPath(res1.FullRelPath)
	before, err := os.Stat(fullPath)
	if err != nil {
		t.Fatalf("stat full: %v", err)
	}
	time.Sleep(10 * time.Millisecond)

	res2, err := s1.Ingest(context.Background(), bytes.NewReader(raw), "b.png", int64(len(raw)))
	if err != nil {
		t.Fatalf("second ingest: %v", err)
	}
	if res2.Media.BLAKE3 != res1.Media.BLAKE3 || res2.FullRelPath != res1.FullRelPath || res2.ThumbRelPath != res1.ThumbRelPath {
		t.Fatalf("hash not stable across ingests: %q vs %q", res1.Media.BLAKE3, res2.Media.BLAKE3)
	}
	if res2.Media.SizeBytes != res1.Media.SizeBytes || res2.Media.PHash != res1.Media.PHash ||
		res2.Media.Width != res1.Media.Width || res2.Media.Height != res1.Media.Height ||
		res2.Media.ThumbWidth != res1.Media.ThumbWidth || res2.Media.ThumbHeight != res1.Media.ThumbHeight {
		t.Fatalf("non-deterministic metadata: %+v vs %+v", res1.Media, res2.Media)
	}
	after, err := os.Stat(fullPath)
	if err != nil {
		t.Fatalf("stat full again: %v", err)
	}
	if !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
		t.Fatalf("existing blob was rewritten on duplicate ingest")
	}

	// A separate service in a fresh data dir derives the same content hash.
	s2 := newTestService(t)
	res3, err := s2.Ingest(context.Background(), bytes.NewReader(raw), "c.png", int64(len(raw)))
	if err != nil {
		t.Fatalf("third ingest: %v", err)
	}
	if res3.Media.BLAKE3 != res1.Media.BLAKE3 {
		t.Fatalf("hash differs across services: %q vs %q", res3.Media.BLAKE3, res1.Media.BLAKE3)
	}
	// No leftover temp files in the blob directory.
	entries, err := os.ReadDir(filepath.Dir(fullPath))
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Fatalf("leftover temp file: %s", e.Name())
		}
	}
}
