package ingest

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif" // Register GIF decoder
	"image/jpeg"
	_ "image/png" // Register PNG decoder
	"io"
	"sync"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // Pure-Go WebP decode only (CGO_ENABLED=0)
)

const (
	// DefaultThumbMaxWidth is the target 480px thumbnail width for 60fps virtual masonry.
	DefaultThumbMaxWidth = 480
	// DefaultThumbQuality is the pure-Go JPEG encoding quality (25-40 KB typical).
	DefaultThumbQuality = 82
	// DefaultAnalysisMaxDim caps images sent over gRPC to py-intel at 1600px.
	DefaultAnalysisMaxDim = 1600
)

// ThumbResult holds the encoded pure-Go JPEG thumbnail and original image dimensions.
type ThumbResult struct {
	JPEGBytes      []byte
	OriginalWidth  int
	OriginalHeight int
	ThumbWidth     int
	ThumbHeight    int
}

// ThumbnailPool performs pure-Go JPEG thumbnailing using a bounded worker semaphore
// and sync.Pool buffer recycling to minimize heap allocations and GC pressure.
type ThumbnailPool struct {
	sem     chan struct{}
	bufPool sync.Pool
	pixPool sync.Pool
}

// NewThumbnailPool creates a bounded pure-Go thumbnail worker pool.
func NewThumbnailPool(workers int) *ThumbnailPool {
	if workers < 1 {
		workers = 1
	}
	return &ThumbnailPool{
		sem: make(chan struct{}, workers),
		bufPool: sync.Pool{
			New: func() any {
				return bytes.NewBuffer(make([]byte, 0, 48*1024))
			},
		},
		pixPool: sync.Pool{
			New: func() any {
				// Reusable backing slice for 480x480 RGBA thumbnails (~920 KB).
				b := make([]uint8, 480*480*4)
				return &b
			},
		},
	}
}

// Generate decodes JPEG/PNG/GIF/WebP in pure Go, resizes proportionally to maxWidth,
// and encodes a JPEG thumbnail (quality 82) under the bounded worker semaphore.
func (p *ThumbnailPool) Generate(ctx context.Context, r io.Reader, maxWidth int) (ThumbResult, error) {
	if maxWidth <= 0 {
		maxWidth = DefaultThumbMaxWidth
	}
	select {
	case p.sem <- struct{}{}:
		defer func() { <-p.sem }()
	case <-ctx.Done():
		return ThumbResult{}, ctx.Err()
	}

	src, _, err := image.Decode(r)
	if err != nil {
		return ThumbResult{}, fmt.Errorf("decode image: %w", err)
	}
	bounds := src.Bounds()
	origW, origH := bounds.Dx(), bounds.Dy()
	if origW <= 0 || origH <= 0 {
		return ThumbResult{}, fmt.Errorf("invalid image dimensions %dx%d", origW, origH)
	}

	dstW, dstH := origW, origH
	if origW > maxWidth {
		dstW = maxWidth
		dstH = max(1, (origH*maxWidth)/origW)
	}

	needed := dstW * dstH * 4
	pixPtr := p.pixPool.Get().(*[]uint8)
	pix := *pixPtr
	if cap(pix) < needed {
		pix = make([]uint8, needed)
	} else {
		pix = pix[:needed]
	}
	dst := &image.RGBA{
		Pix:    pix,
		Stride: dstW * 4,
		Rect:   image.Rect(0, 0, dstW, dstH),
	}
	draw.BiLinear.Scale(dst, dst.Rect, src, bounds, draw.Over, nil)

	buf := p.bufPool.Get().(*bytes.Buffer)
	buf.Reset()
	err = jpeg.Encode(buf, dst, &jpeg.Options{Quality: DefaultThumbQuality})

	// Return pooled buffers cleanly.
	*pixPtr = pix[:cap(pix)]
	p.pixPool.Put(pixPtr)
	if err != nil {
		p.bufPool.Put(buf)
		return ThumbResult{}, fmt.Errorf("encode jpeg thumbnail: %w", err)
	}
	out := make([]byte, buf.Len())
	copy(out, buf.Bytes())
	p.bufPool.Put(buf)

	return ThumbResult{
		JPEGBytes:      out,
		OriginalWidth:  origW,
		OriginalHeight: origH,
		ThumbWidth:     dstW,
		ThumbHeight:    dstH,
	}, nil
}

// PrepareAnalysisJPEG resizes an image proportionally so max(width, height) <= maxDim
// and returns compact JPEG bytes suitable for gRPC AnalyzeBatch transport (~120 KB).
func PrepareAnalysisJPEG(r io.Reader, maxDim int) ([]byte, error) {
	if maxDim <= 0 {
		maxDim = DefaultAnalysisMaxDim
	}
	src, _, err := image.Decode(r)
	if err != nil {
		return nil, fmt.Errorf("decode analysis image: %w", err)
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dstW, dstH := w, h
	longest := max(w, h)
	if longest > maxDim {
		dstW = max(1, (w*maxDim)/longest)
		dstH = max(1, (h*maxDim)/longest)
	}

	target := src
	if dstW != w || dstH != h {
		rgba := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
		draw.BiLinear.Scale(rgba, rgba.Rect, src, b, draw.Over, nil)
		target = rgba
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, target, &jpeg.Options{Quality: 85}); err != nil {
		return nil, fmt.Errorf("encode analysis jpeg: %w", err)
	}
	return buf.Bytes(), nil
}
