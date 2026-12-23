package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	webp "github.com/gen2brain/webp"
)

func readBlob(t *testing.T, s *Service, rel string) []byte {
	t.Helper()
	rc, err := s.OpenBlob(rel)
	if err != nil {
		t.Fatalf("OpenBlob(%q): %v", rel, err)
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read blob: %v", err)
	}
	return b
}

func decodeWebP(t *testing.T, b []byte) image.Image {
	t.Helper()
	img, err := webp.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("decode webp: %v", err)
	}
	return img
}

func hasTransparency(img image.Image) bool {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a < 0xffff {
				return true
			}
		}
	}
	return false
}

// makeHugePNGHeader returns a PNG signature + IHDR claiming w x h pixels.
func makeHugePNGHeader(w, h uint32) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A})
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], w)
	binary.BigEndian.PutUint32(ihdr[4:8], h)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // color type RGB
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(ihdr)))
	buf.WriteString("IHDR")
	buf.Write(ihdr)
	_ = binary.Write(&buf, binary.BigEndian, crc32.ChecksumIEEE(append([]byte("IHDR"), ihdr...)))
	return buf.Bytes()
}

func TestIngestRejectsUnsupportedTypes(t *testing.T) {
	s := newTestService(t)
	cases := map[string][]byte{
		"svg":        []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"html":       []byte(`<!doctype html><html><body><script>alert(1)</script></body></html>`),
		"pdf":        []byte("%PDF-1.7\n1 0 obj\n<<>>\nendobj\n"),
		"random":     bytes.Repeat([]byte{0x13, 0x37, 0x42}, 64),
		"text":       []byte("just some plain text pretending to be an image"),
		"bmp":        []byte("BM\x36\x00\x00\x00\x00\x00\x00\x00\x36\x00\x00\x00"),
		"tiff":       []byte("II*\x00\x08\x00\x00\x00"),
		"svg-in-png": append([]byte("not png "), []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)...),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := s.Ingest(context.Background(), bytes.NewReader(data), name, int64(len(data)))
			if !errors.Is(err, ErrUnsupportedType) {
				t.Fatalf("got %v, want ErrUnsupportedType", err)
			}
		})
	}
}

func TestIngestRejectsInvalidImages(t *testing.T) {
	s := newTestService(t)
	cases := map[string][]byte{
		"empty":          nil,
		"png_magic_only": []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A},
		"png_garbage":    append([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}, bytes.Repeat([]byte{0x41}, 128)...),
		"gif_polyglot":   append([]byte("GIF89a\x01\x00\x01\x00\x00\x00\x00"), []byte("<script>alert(1)</script>")...),
		"jpeg_truncated": []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00},
		"webp_bad_riff":  []byte("RIFF\x10\x00\x00\x00WEBPgarbagegarbage"),
		"png_bad_crc_ihdr": func() []byte {
			b := makeHugePNGHeader(10, 10)
			b[len(b)-1] ^= 0xFF // corrupt CRC
			return b
		}(),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := s.Ingest(context.Background(), bytes.NewReader(data), name, int64(len(data)))
			if !errors.Is(err, ErrInvalidImage) {
				t.Fatalf("got %v, want ErrInvalidImage", err)
			}
		})
	}
}

func TestIngestRejectsTooManyPixels(t *testing.T) {
	s := newTestService(t) // MaxPixels default 35,000,000
	data := makeHugePNGHeader(10000, 10000)
	_, err := s.Ingest(context.Background(), bytes.NewReader(data), "bomb.png", int64(len(data)))
	if !errors.Is(err, ErrTooManyPixels) {
		t.Fatalf("got %v, want ErrTooManyPixels", err)
	}
}

func TestIngestSizeLimits(t *testing.T) {
	cfg := DefaultConfig(t.TempDir())
	cfg.MaxImageBytes = 512
	s := mustNew(t, cfg)
	raw := makeTestPNG(t, 64, 64)
	if len(raw) > 512 {
		t.Fatalf("test png unexpectedly large: %d", len(raw))
	}

	// Declared size over limit is rejected before reading.
	_, err := s.Ingest(context.Background(), bytes.NewReader(raw), "x.png", 513)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("declared oversize: got %v, want ErrTooLarge", err)
	}
	// Actual stream over limit is rejected even if declared size lies.
	big := append(append([]byte{}, raw...), make([]byte, 600)...)
	_, err = s.Ingest(context.Background(), bytes.NewReader(big), "x.png", -1)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("actual oversize: got %v, want ErrTooLarge", err)
	}
	_, err = s.Ingest(context.Background(), bytes.NewReader(big), "x.png", 0)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("actual oversize with declared 0: got %v, want ErrTooLarge", err)
	}
	// Exactly at the limit is accepted.
	exact := make([]byte, 512)
	copy(exact, raw)
	// trailing zeros after IEND are ignored by PNG decoder, then re-encoded.
	if _, err := s.Ingest(context.Background(), bytes.NewReader(exact), "x.png", 512); err != nil {
		t.Fatalf("exact limit should pass: %v", err)
	}
}

func TestIngestSmallImageNotUpscaled(t *testing.T) {
	s := newTestService(t)
	raw := makeTestPNG(t, 40, 20)
	res, err := s.Ingest(context.Background(), bytes.NewReader(raw), "small.png", int64(len(raw)))
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if res.Media.Width != 40 || res.Media.Height != 20 {
		t.Fatalf("small full dims = %dx%d", res.Media.Width, res.Media.Height)
	}
	if res.Media.ThumbWidth != 40 || res.Media.ThumbHeight != 20 {
		t.Fatalf("small thumb dims = %dx%d", res.Media.ThumbWidth, res.Media.ThumbHeight)
	}
}

func TestIngestGIFUsesFirstFrame(t *testing.T) {
	pal := color.Palette{color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 0}}
	frame1 := image.NewPaletted(image.Rect(0, 0, 50, 30), pal)
	frame2 := image.NewPaletted(image.Rect(0, 0, 30, 20), pal)
	var buf bytes.Buffer
	g := &gif.GIF{Image: []*image.Paletted{frame1, frame2}, Delay: []int{10, 10}}
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("encode gif: %v", err)
	}
	s := newTestService(t)
	res, err := s.Ingest(context.Background(), bytes.NewReader(buf.Bytes()), "anim.gif", int64(buf.Len()))
	if err != nil {
		t.Fatalf("Ingest gif: %v", err)
	}
	if res.Media.Width != 50 || res.Media.Height != 30 {
		t.Fatalf("gif dims = %dx%d, want first frame 50x30", res.Media.Width, res.Media.Height)
	}
}

func TestIngestWebPInput(t *testing.T) {
	s := newTestService(t)
	raw := makeTestPNG(t, 80, 60)
	first, err := s.Ingest(context.Background(), bytes.NewReader(raw), "in.png", int64(len(raw)))
	if err != nil {
		t.Fatalf("Ingest png: %v", err)
	}
	webpBytes := readBlob(t, s, first.FullRelPath)

	second, err := s.Ingest(context.Background(), bytes.NewReader(webpBytes), "in.webp", int64(len(webpBytes)))
	if err != nil {
		t.Fatalf("Ingest webp: %v", err)
	}
	if second.Media.Width != 80 || second.Media.Height != 60 || second.Media.MimeType != "image/webp" {
		t.Fatalf("webp ingest result: %+v", second.Media)
	}
}

func TestOpenBlobPathValidation(t *testing.T) {
	s := newTestService(t)
	raw := makeTestPNG(t, 64, 64)
	res, err := s.Ingest(context.Background(), bytes.NewReader(raw), "x.png", int64(len(raw)))
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}

	// Write a secret outside media dir to ensure traversal never reaches it.
	secret := filepath.Join(filepath.Dir(s.mediaDir), "secret.webp")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write secret: %v", err)
	}

	bad := []string{
		"",
		".",
		"..",
		"../secret.webp",
		"full/../../secret.webp",
		"full/" + res.Media.BLAKE3[:2] + "/../../../secret.webp",
		"full/../thumb/" + res.Media.BLAKE3 + ".webp",
		"/full/" + res.Media.BLAKE3[:2] + "/" + res.Media.BLAKE3 + ".webp",
		`full\` + res.Media.BLAKE3[:2] + `\` + res.Media.BLAKE3 + ".webp",
		"full/" + res.Media.BLAKE3[:2] + "/" + res.Media.BLAKE3 + ".png",
		"full/" + res.Media.BLAKE3[:2] + "/" + res.Media.BLAKE3 + ".webp\x00.png",
		"full//" + res.Media.BLAKE3 + ".webp",
		"full/./" + res.Media.BLAKE3 + ".webp",
		"other/" + res.Media.BLAKE3[:2] + "/" + res.Media.BLAKE3 + ".webp",
		"full/" + res.Media.BLAKE3 + ".webp",
		"secret.webp",
	}
	for _, p := range bad {
		rc, err := s.OpenBlob(p)
		if rc != nil {
			rc.Close()
		}
		if !errors.Is(err, ErrInvalidPath) {
			t.Errorf("OpenBlob(%q) = %v, want ErrInvalidPath", p, err)
		}
	}

	// Valid paths still work.
	for _, p := range []string{res.FullRelPath, res.ThumbRelPath} {
		b := readBlob(t, s, p)
		if len(b) == 0 {
			t.Errorf("empty blob for %q", p)
		}
	}
	// Clean path that does not exist yields fs.ErrNotExist, not ErrInvalidPath.
	missing := "full/zz/" + strings.Repeat("z", 64) + ".webp"
	_, err = s.OpenBlob(missing)
	if !errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrInvalidPath) {
		t.Fatalf("OpenBlob(missing) = %v, want os.ErrNotExist", err)
	}
}

func TestSanitizeFilename(t *testing.T) {
	cases := []struct{ in, want string }{
		{"photo.png", "photo.png"},
		{`C:\Users\x\photo.png`, "photo.png"},
		{"../../etc/passwd", "passwd"},
		{"dir/sub/photo.jpg", "photo.jpg"},
		{"bad\x00\x1bname\n.png", "badname.png"},
		{"  spaced  ", "spaced"},
		{"", "image"},
		{"...", "..."},
		{"dir/", "image"},
		{strings.Repeat("a", 200) + ".png", strings.Repeat("a", 120)},
		{"\u202eexe.png", "exe.png"},
	}
	for _, tc := range cases {
		if got := SanitizeFilename(tc.in); got != tc.want {
			t.Errorf("SanitizeFilename(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFitWithin(t *testing.T) {
	cases := []struct {
		w, h, max, wantW, wantH int
	}{
		{4000, 3000, 2000, 2000, 1500},
		{3000, 4000, 2000, 1500, 2000},
		{100, 50, 2000, 100, 50},
		{1000, 1, 100, 100, 1},
		{1, 1000, 100, 1, 100},
		{360, 360, 360, 360, 360},
		{361, 360, 360, 360, 359},
	}
	for _, tc := range cases {
		gw, gh := fitWithin(tc.w, tc.h, tc.max)
		if gw != tc.wantW || gh != tc.wantH {
			t.Errorf("fitWithin(%d,%d,%d) = %dx%d, want %dx%d", tc.w, tc.h, tc.max, gw, gh, tc.wantW, tc.wantH)
		}
		if gw > tc.max || gh > tc.max || gw < 1 || gh < 1 {
			t.Errorf("fitWithin(%d,%d,%d) out of bounds: %dx%d", tc.w, tc.h, tc.max, gw, gh)
		}
	}
}
