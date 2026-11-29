//go:build ignore

// Command upload_load drives concurrent multipart PNG uploads against RecallVault go-core
// to exercise streaming SHA-256, pure-Go JPEG thumbnailing (ThumbnailPool + sync.Pool),
// PostgreSQL persistence, and Valkey Streams enqueue during pprof profiling.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

func buildUniquePNG(seed int, width, height int) ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	// Fast gradient pattern with unique per-seed stripe so every upload has a distinct SHA-256
	// and executes full pure-Go PNG decode + BiLinear resize + JPEG encode.
	rOff := uint8((seed * 37) % 251)
	gOff := uint8((seed * 73) % 251)
	bOff := uint8((seed * 113) % 251)
	for y := 0; y < height; y++ {
		row := y * img.Stride
		for x := 0; x < width; x++ {
			off := row + x*4
			img.Pix[off] = uint8((x+int(rOff))&0xff)
			img.Pix[off+1] = uint8((y+int(gOff))&0xff)
			img.Pix[off+2] = uint8(((x^y)+int(bOff))&0xff)
			img.Pix[off+3] = 255
		}
	}
	img.SetRGBA(seed%width, (seed/width)%height, color.RGBA{R: rOff, G: gOff, B: bOff, A: 255})
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func main() {
	urlFlag := flag.String("url", "http://127.0.0.1:18081/direct/v1/ingest/file", "upload endpoint")
	secretFlag := flag.String("internal-secret", "dev-internal-secret-change-me-32b", "X-Internal-Secret header")
	userIDFlag := flag.String("user-id", "", "X-User-ID header")
	concurrency := flag.Int("concurrency", 10, "number of concurrent upload workers")
	duration := flag.Duration("duration", 22*time.Second, "load duration")
	width := flag.Int("width", 1280, "PNG width")
	height := flag.Int("height", 720, "PNG height")
	flag.Parse()

	if *userIDFlag == "" {
		fmt.Fprintln(os.Stderr, "-user-id is required")
		os.Exit(1)
	}

	// Pre-generate a pool of 24 distinct 1280x720 PNGs, then mutate a PNG tEXt/seed byte per request
	// so the load generator itself never becomes CPU-bound while every server upload has a unique SHA-256.
	basePNGs := make([][]byte, 24)
	for i := range basePNGs {
		b, err := buildUniquePNG(i+1, *width, *height)
		if err != nil {
			fmt.Fprintf(os.Stderr, "generate base png %d: %v\n", i, err)
			os.Exit(1)
		}
		basePNGs[i] = b
	}

	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        *concurrency * 2,
			MaxIdleConnsPerHost: *concurrency * 2,
		},
	}

	var seq atomic.Int64
	var okCount atomic.Int64
	var errCount atomic.Int64
	var firstErr string
	var mu sync.Mutex
	var latencies []float64
	recordErr := func(msg string) {
		errCount.Add(1)
		mu.Lock()
		if firstErr == "" {
			firstErr = msg
		}
		mu.Unlock()
	}

	deadline := time.Now().Add(*duration)
	tStart := time.Now()
	var wg sync.WaitGroup

	for w := 0; w < *concurrency; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for time.Now().Before(deadline) {
				id := seq.Add(1)
				base := basePNGs[int(id)%len(basePNGs)]
				// Append a harmless trailing comment after PNG IEND so image.Decode still succeeds
				// while SHA-256 is 100% unique for every upload (zero dedup shortcut!).
				payload := make([]byte, len(base)+16)
				copy(payload, base)
				copy(payload[len(base):], fmt.Sprintf("rv-pprof-%07d", id))

				var body bytes.Buffer
				mw := multipart.NewWriter(&body)
				_ = mw.WriteField("title", fmt.Sprintf("pprof-upload-%d", id))
				_ = mw.WriteField("source_channel", "agent")
				_ = mw.WriteField("priority", "bulk")
				part, err := mw.CreateFormFile("file", fmt.Sprintf("shot-%d.png", id))
				if err != nil {
					errCount.Add(1)
					continue
				}
				_, _ = part.Write(payload)
				_ = mw.Close()

				req, err := http.NewRequest(http.MethodPost, *urlFlag, &body)
				if err != nil {
					errCount.Add(1)
					continue
				}
				req.Header.Set("Content-Type", mw.FormDataContentType())
				req.Header.Set("X-Internal-Secret", *secretFlag)
				req.Header.Set("X-User-ID", *userIDFlag)

				reqT0 := time.Now()
				resp, err := client.Do(req)
				latMs := float64(time.Since(reqT0).Microseconds()) / 1000.0
				if err != nil {
					recordErr(err.Error())
					continue
				}
				respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
				_ = resp.Body.Close()

				if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusOK {
					okCount.Add(1)
					mu.Lock()
					latencies = append(latencies, latMs)
					mu.Unlock()
				} else {
					recordErr(fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(respBody)))
				}
			}
		}(w)
	}

	wg.Wait()
	elapsed := time.Since(tStart).Seconds()

	sort.Float64s(latencies)
	pct := func(p float64) float64 {
		if len(latencies) == 0 {
			return 0
		}
		idx := int(float64(len(latencies)-1) * p)
		return latencies[idx]
	}

	fmt.Printf("upload_load_complete: ok=%d err=%d elapsed_s=%.2f qps=%.2f p50_ms=%.2f p95_ms=%.2f p99_ms=%.2f img=%dx%d avg_png_kb=%.1f\n",
		okCount.Load(), errCount.Load(), elapsed, float64(okCount.Load())/elapsed,
		pct(0.50), pct(0.95), pct(0.99), *width, *height, float64(len(basePNGs[0]))/1024.0)
	if firstErr != "" {
		fmt.Fprintf(os.Stderr, "first_error: %s\n", firstErr)
	}
	if okCount.Load() == 0 {
		os.Exit(1)
	}
}
