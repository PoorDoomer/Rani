package media

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	webp "github.com/gen2brain/webp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// decodeConfig parses image headers only, converting panics from untrusted
// codec input into errors so a malformed image cannot crash the worker.
func decodeConfig(data []byte) (cfg image.Config, err error) {
	defer func() {
		if r := recover(); r != nil {
			cfg = image.Config{}
			err = fmt.Errorf("config panic: %v", r)
		}
	}()
	cfg, _, err = image.DecodeConfig(bytes.NewReader(data))
	return cfg, err
}

// decodeImage fully decodes the image (first frame for GIF/animated WebP).
func decodeImage(data []byte) (img image.Image, err error) {
	defer func() {
		if r := recover(); r != nil {
			img = nil
			err = fmt.Errorf("decode panic: %v", r)
		}
	}()
	img, _, err = image.Decode(bytes.NewReader(data))
	return img, err
}

// toNRGBA copies any decoded image into a fresh non-premultiplied RGBA image,
// preserving alpha for PNG/GIF/WebP and dropping every non-pixel artifact.
func toNRGBA(src image.Image) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

// fitWithin scales (w,h) down proportionally so both fit within max.
// It never upscales. Resulting dimensions are always at least 1x1.
func fitWithin(w, h, max int) (int, int) {
	if w <= 0 || h <= 0 || max <= 0 || (w <= max && h <= max) {
		return w, h
	}
	if w >= h {
		nw := max
		nh := int((int64(h)*int64(max) + int64(w)/2) / int64(w))
		if nh < 1 {
			nh = 1
		}
		return nw, nh
	}
	nh := max
	nw := int((int64(w)*int64(max) + int64(h)/2) / int64(h))
	if nw < 1 {
		nw = 1
	}
	return nw, nh
}

// prepareFull converts the decoded image to NRGBA and downscales it with
// CatmullRom if its largest dimension exceeds maxDim.
func prepareFull(src image.Image, maxDim int) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	tw, th := fitWithin(w, h, maxDim)
	if tw == w && th == h {
		return toNRGBA(src)
	}
	dst := image.NewNRGBA(image.Rect(0, 0, tw, th))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	return dst
}

// fitImage scales src down (preserving aspect ratio) to ThumbMax. If it
// already fits, src itself is returned (no copy needed).
func fitImage(src *image.NRGBA, maxDim int) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	tw, th := fitWithin(w, h, maxDim)
	if tw == w && th == h {
		return src
	}
	dst := image.NewNRGBA(image.Rect(0, 0, tw, th))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	return dst
}

// encodeWebP encodes a fresh WebP stream from pixels only (no metadata).
func encodeWebP(img image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	err := webp.Encode(&buf, img, webp.Options{
		Quality: quality,
		Method:  4,
	})
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// dHash64 computes a 64-bit difference hash from a 9x8 grayscale thumbnail.
// Bit (y*8+x) is set when the left pixel is brighter than its right neighbor.
func dHash64(src image.Image) int64 {
	const gw, gh = 9, 8
	small := image.NewNRGBA(image.Rect(0, 0, gw, gh))
	xdraw.ApproxBiLinear.Scale(small, small.Bounds(), src, src.Bounds(), draw.Src, nil)

	var lum [gh][gw]int
	for y := 0; y < gh; y++ {
		for x := 0; x < gw; x++ {
			c := small.NRGBAAt(x, y)
			lum[y][x] = (299*int(c.R) + 587*int(c.G) + 114*int(c.B)) / 1000
		}
	}
	var hash uint64
	for y := 0; y < gh; y++ {
		for x := 0; x < gw-1; x++ {
			hash <<= 1
			if lum[y][x] > lum[y][x+1] {
				hash |= 1
			}
		}
	}
	return int64(hash)
}
