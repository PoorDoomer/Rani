// Package media implements sandbox-safe image ingestion for Rani.
//
// Every uploaded image is sniffed against a strict magic-byte allowlist
// (JPEG, PNG, GIF, WebP), decoded in-process, checked against a pixel cap,
// and re-encoded from raw pixels into a fresh WebP blob. Re-encoding from
// pixels strips all EXIF/GPS/IPTC/XMP metadata and trailing polyglot payloads.
//
// Sanitized blobs are content-addressed by the BLAKE3 digest of the encoded
// full WebP and stored atomically under:
//
//	<DataDir>/media/full/<ab>/<hash>.webp
//	<DataDir>/media/thumb/<ab>/<hash>.webp
package media

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/PoorDoomer/Rani/internal/domain"
	"github.com/zeebo/blake3"
)

// Typed ingestion errors so HTTP handlers can map them to Arabic messages.
var (
	ErrTooLarge        = errors.New("media: image exceeds maximum allowed size")
	ErrUnsupportedType = errors.New("media: unsupported image type")
	ErrTooManyPixels   = errors.New("media: image exceeds maximum allowed pixel count")
	ErrInvalidImage    = errors.New("media: invalid or corrupt image")
	ErrInvalidPath     = errors.New("media: invalid blob path")
)

const (
	maxFilenameRunes = 120
	webpExt          = ".webp"
)

// Config controls media ingestion limits and encoding quality.
type Config struct {
	DataDir       string
	MaxImageBytes int64
	MaxDimension  int
	ThumbMax      int
	MaxPixels     int
	FullQuality   int
	ThumbQuality  int
}

// DefaultConfig returns production-sane defaults rooted at dataDir.
func DefaultConfig(dataDir string) Config {
	return Config{
		DataDir:       dataDir,
		MaxImageBytes: 8 << 20, // 8 MiB
		MaxDimension:  2000,
		ThumbMax:      360,
		MaxPixels:     35_000_000,
		FullQuality:   82,
		ThumbQuality:  75,
	}
}

// Result is the outcome of a successful Ingest.
type Result struct {
	Media            domain.Media
	FullRelPath      string
	ThumbRelPath     string
	OriginalFilename string
}

// Service performs image ingestion and serves sanitized blobs from local disk.
type Service struct {
	cfg      Config
	mediaDir string
}

// New creates the media storage directory layout under cfg.DataDir.
func New(cfg Config) (*Service, error) {
	def := DefaultConfig(cfg.DataDir)
	if cfg.DataDir == "" {
		return nil, errors.New("media: DataDir is required")
	}
	if cfg.MaxImageBytes <= 0 {
		cfg.MaxImageBytes = def.MaxImageBytes
	}
	if cfg.MaxDimension <= 0 {
		cfg.MaxDimension = def.MaxDimension
	}
	if cfg.ThumbMax <= 0 {
		cfg.ThumbMax = def.ThumbMax
	}
	if cfg.MaxPixels <= 0 {
		cfg.MaxPixels = def.MaxPixels
	}
	if cfg.FullQuality <= 0 || cfg.FullQuality > 100 {
		cfg.FullQuality = def.FullQuality
	}
	if cfg.ThumbQuality <= 0 || cfg.ThumbQuality > 100 {
		cfg.ThumbQuality = def.ThumbQuality
	}

	mediaDir := filepath.Join(cfg.DataDir, "media")
	for _, sub := range []string{"full", "thumb"} {
		if err := os.MkdirAll(filepath.Join(mediaDir, sub), 0o755); err != nil {
			return nil, fmt.Errorf("media: create %s dir: %w", sub, err)
		}
	}
	return &Service{cfg: cfg, mediaDir: mediaDir}, nil
}

// Ingest validates, sanitizes, re-encodes and stores an uploaded image.
func (s *Service) Ingest(ctx context.Context, r io.Reader, filename string, declaredSize int64) (*Result, error) {
	if declaredSize > s.cfg.MaxImageBytes {
		return nil, ErrTooLarge
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	data, err := readLimited(r, s.cfg.MaxImageBytes)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, ErrInvalidImage
	}
	if !hasAllowedMagic(data) {
		return nil, ErrUnsupportedType
	}

	imgCfg, err := decodeConfig(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidImage, err)
	}
	if imgCfg.Width <= 0 || imgCfg.Height <= 0 {
		return nil, ErrInvalidImage
	}
	if int64(imgCfg.Width)*int64(imgCfg.Height) > int64(s.cfg.MaxPixels) {
		return nil, ErrTooManyPixels
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	src, err := decodeImage(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidImage, err)
	}

	// Re-encode full image (downscaled to MaxDimension) and thumbnail as WebP.
	fullImg := prepareFull(src, s.cfg.MaxDimension)
	fullBytes, err := encodeWebP(fullImg, s.cfg.FullQuality)
	if err != nil {
		return nil, fmt.Errorf("media: encode full image: %w", err)
	}
	fw, fh := fullImg.Bounds().Dx(), fullImg.Bounds().Dy()

	thumbImg := fitImage(fullImg, s.cfg.ThumbMax)
	thumbBytes, err := encodeWebP(thumbImg, s.cfg.ThumbQuality)
	if err != nil {
		return nil, fmt.Errorf("media: encode thumbnail: %w", err)
	}
	tw, th := thumbImg.Bounds().Dx(), thumbImg.Bounds().Dy()

	sum := blake3.Sum256(fullBytes)
	hash := hex.EncodeToString(sum[:])
	fullRel := FullRelPath(hash)
	thumbRel := ThumbRelPath(hash)

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.writeBlob(fullRel, fullBytes); err != nil {
		return nil, fmt.Errorf("media: store full blob: %w", err)
	}
	if err := s.writeBlob(thumbRel, thumbBytes); err != nil {
		return nil, fmt.Errorf("media: store thumb blob: %w", err)
	}

	return &Result{
		Media: domain.Media{
			BLAKE3:      hash,
			MimeType:    "image/webp",
			SizeBytes:   len(fullBytes),
			Width:       fw,
			Height:      fh,
			ThumbWidth:  tw,
			ThumbHeight: th,
			PHash:       dHash64(fullImg),
			DurationMs:  0,
			RefCount:    1,
			CreatedAt:   time.Now().UTC(),
		},
		FullRelPath:      fullRel,
		ThumbRelPath:     thumbRel,
		OriginalFilename: SanitizeFilename(filename),
	}, nil
}

// readLimited reads at most max+1 bytes and rejects anything larger.
func readLimited(r io.Reader, max int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, fmt.Errorf("media: read upload: %w", err)
	}
	if int64(len(data)) > max {
		return nil, ErrTooLarge
	}
	return data, nil
}

// hasAllowedMagic allows only JPEG, PNG, GIF and WebP (RIFF....WEBP).
func hasAllowedMagic(b []byte) bool {
	switch {
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return true
	case len(b) >= 8 && bytes.Equal(b[:8], []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
		return true
	case len(b) >= 6 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a"):
		return true
	case len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return true
	default:
		return false
	}
}

// OpenBlob opens a sanitized blob after validating its relative path.
func (s *Service) OpenBlob(relPath string) (io.ReadCloser, error) {
	if !validRelPath(relPath) {
		return nil, ErrInvalidPath
	}
	f, err := os.Open(s.AbsPath(relPath))
	if err != nil {
		return nil, err
	}
	return f, nil
}

func validRelPath(relPath string) bool {
	if relPath == "" || len(relPath) > 512 {
		return false
	}
	if strings.ContainsAny(relPath, "\\\x00") || strings.HasPrefix(relPath, "/") {
		return false
	}
	if path.Clean(relPath) != relPath || strings.Contains(relPath, "..") {
		return false
	}
	if !strings.HasSuffix(relPath, webpExt) || len(relPath) <= len(webpExt) {
		return false
	}
	parts := strings.Split(relPath, "/")
	if len(parts) != 3 || parts[0] != "full" && parts[0] != "thumb" {
		return false
	}
	if parts[1] == "" || parts[2] == webpExt || parts[2] == "."+webpExt {
		return false
	}
	return true
}

// AbsPath maps a relative blob path to its absolute location on disk.
func (s *Service) AbsPath(relPath string) string {
	return filepath.Join(s.mediaDir, filepath.FromSlash(relPath))
}

// FullRelPath returns the content-addressed relative path of a full blob.
func FullRelPath(hash string) string {
	return blobRelPath("full", hash)
}

// ThumbRelPath returns the content-addressed relative path of a thumb blob.
func ThumbRelPath(hash string) string {
	return blobRelPath("thumb", hash)
}

func blobRelPath(kind, hash string) string {
	prefix := "00"
	if len(hash) >= 2 {
		prefix = hash[:2]
	}
	return kind + "/" + prefix + "/" + hash + webpExt
}

// writeBlob writes data atomically (temp file + rename) if the blob does not
// already exist. Existing blobs are left untouched, making ingestion idempotent.
func (s *Service) writeBlob(relPath string, data []byte) error {
	if _, err := os.Stat(s.AbsPath(relPath)); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	dest := s.AbsPath(relPath)
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dest); err != nil {
		// A concurrent writer may have created the same content-addressed
		// blob; treat that as success.
		if _, statErr := os.Stat(dest); statErr == nil {
			_ = os.Remove(tmpName)
			return nil
		}
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// SanitizeFilename strips directories, control/format characters and limits
// the display filename to 120 characters. It never returns an empty string.
func SanitizeFilename(name string) string {
	// Base name only, accepting both slash styles regardless of host OS.
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	var b strings.Builder
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
	}
	name = strings.TrimSpace(b.String())
	if runes := []rune(name); len(runes) > maxFilenameRunes {
		name = strings.TrimSpace(string(runes[:maxFilenameRunes]))
	}
	if name == "" || name == "." || name == ".." {
		return "image"
	}
	return name
}
