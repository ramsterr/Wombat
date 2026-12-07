package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// gradient is a deterministic, poorly compressible image so the encoded size
// is realistic enough for the payload budget.
func gradient(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = byte(i / 4 % 251)
		img.Pix[i+1] = byte(i / 4 / 251 % 253)
		img.Pix[i+2] = byte(i / 4 / 7 % 241)
		img.Pix[i+3] = 255
	}
	return img
}

func encodePNGFile(t *testing.T, dir, name string, img image.Image) string {
	t.Helper()
	path := filepath.Join(dir, name)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// pngHeader is a valid PNG signature and IHDR chunk without pixel data. It is
// enough for DecodeConfig, so oversized dimensions can be tested without
// allocating a huge bitmap.
func pngHeader(w, h int) []byte {
	return pngHeaderDepth(w, h, 8)
}

func pngHeaderDepth(w, h int, depth byte) []byte {
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(h))
	ihdr[8] = depth
	ihdr[9] = 2
	var buf bytes.Buffer
	buf.WriteString("\x89PNG\r\n\x1a\n")
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(ihdr)))
	buf.WriteString("IHDR")
	buf.Write(ihdr)
	crc := crc32.NewIEEE()
	_, _ = crc.Write([]byte("IHDR"))
	_, _ = crc.Write(ihdr)
	_ = binary.Write(&buf, binary.BigEndian, crc.Sum32())
	buf.WriteString("\x00\x00\x00\x00IEND\xaeB`\x82")
	return buf.Bytes()
}

func TestPrepareRejectsSixteenBitPNGByDecodedMemory(t *testing.T) {
	_, err := PrepareBytes(Options{}, pngHeaderDepth(4000, 4000, 16), "image/png", "deep.png")
	if err == nil {
		t.Fatal("a 16-bit 4000x4000 PNG should exceed the decode budget")
	}
	if !errors.Is(err, ErrDecodeTooLarge) {
		t.Fatalf("error = %v, want ErrDecodeTooLarge", err)
	}
}

func webpHeader(w, h int) []byte {
	b := make([]byte, 30)
	copy(b[0:4], "RIFF")
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(b)-8))
	copy(b[8:12], "WEBP")
	copy(b[12:16], "VP8X")
	binary.LittleEndian.PutUint32(b[16:20], 10)
	put24(b[24:27], uint32(w-1))
	put24(b[27:30], uint32(h-1))
	return b
}

func put24(b []byte, v uint32) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
	b[2] = byte(v >> 16)
}

func TestPreparePathDownscalesLargeImage(t *testing.T) {
	dir := t.TempDir()
	src := encodePNGFile(t, dir, "big.png", gradient(3000, 2000))

	outDir := t.TempDir()
	out, err := PreparePath(Options{Dir: outDir}, src, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if !out.Changed || out.Path == src {
		t.Fatalf("image was not rewritten: %+v", out)
	}
	if out.Width > DefaultMaxDimension || out.Height > DefaultMaxDimension {
		t.Fatalf("size = %dx%d", out.Width, out.Height)
	}
	if out.Size > DefaultMaxPayload {
		t.Fatalf("payload = %d bytes", out.Size)
	}
	if out.MIME != "image/png" && out.MIME != "image/jpeg" {
		t.Fatalf("mime = %q", out.MIME)
	}
	if !strings.Contains(out.Note, "downscaled") {
		t.Fatalf("note = %q", out.Note)
	}
	f, err := os.Open(out.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cfg, format, err := image.DecodeConfig(f)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != out.Width || cfg.Height != out.Height {
		t.Fatalf("decoded %dx%d, reported %dx%d", cfg.Width, cfg.Height, out.Width, out.Height)
	}
	if mimeForFormat(format) != out.MIME {
		t.Fatalf("format %q does not match mime %q", format, out.MIME)
	}
	again, err := PreparePath(Options{Dir: outDir}, src, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if again.Path != out.Path || again.Size != out.Size {
		t.Fatalf("preparation should be deterministic: %+v vs %+v", again, out)
	}
}

func TestPreparePathKeepsSmallImage(t *testing.T) {
	dir := t.TempDir()
	src := encodePNGFile(t, dir, "small.png", gradient(320, 240))
	outDir := t.TempDir()
	out, err := PreparePath(Options{Dir: outDir}, src, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if out.Changed || out.Path != src || out.MIME != "image/png" {
		t.Fatalf("small image was rewritten: %+v", out)
	}
	if out.Width != 320 || out.Height != 240 || out.Note != "" {
		t.Fatalf("out = %+v", out)
	}
}

func TestPrepareSerializesDecodes(t *testing.T) {
	resetDecodeStats()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, gradient(1600, 1200), &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()

	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := PrepareBytes(Options{}, data, "image/jpeg", "shot.jpg")
			if err != nil {
				errs <- err
				return
			}
			if out.Width > DefaultMaxDimension || out.Height > DefaultMaxDimension {
				errs <- fmt.Errorf("prepared size %dx%d", out.Width, out.Height)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("prepare: %v", err)
		}
	}
	active, peak := decodeStats()
	if active != 0 {
		t.Fatalf("%d decodes still active", active)
	}
	if peak != 1 {
		t.Fatalf("peak concurrent decodes = %d, want 1", peak)
	}
}

func TestPrepareRejectsOversizedDimensions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "huge.png")
	if err := os.WriteFile(path, pngHeader(9000, 8000), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := PreparePath(Options{Dir: t.TempDir()}, path, "image/png"); err == nil {
		t.Fatal("a 9000x8000 image should be refused before decoding")
	} else if !strings.Contains(err.Error(), "9000x8000") || !strings.Contains(err.Error(), "memory") {
		t.Fatalf("error = %v", err)
	}

	if _, err := PrepareBytes(Options{}, pngHeader(20000, 20000), "image/png", "bomb.png"); err == nil {
		t.Fatal("a 20000x20000 image should be refused")
	}

	big := filepath.Join(dir, "source.png")
	if err := os.WriteFile(big, make([]byte, MaxSourceBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := PreparePath(Options{Dir: t.TempDir()}, big, "image/png"); err == nil || !strings.Contains(err.Error(), "largest image source") {
		t.Fatalf("error = %v", err)
	}
}

func TestPrepareHandlesWebPAndGarbage(t *testing.T) {
	small := webpHeader(640, 480)
	out, err := PrepareBytes(Options{}, small, "image/webp", "small.webp")
	if err != nil {
		t.Fatal(err)
	}
	if out.Changed || out.MIME != "image/webp" || out.Width != 640 || out.Height != 480 {
		t.Fatalf("small webp should pass through: %+v", out)
	}

	if _, err := PrepareBytes(Options{}, webpHeader(4000, 3000), "image/webp", "big.webp"); err == nil {
		t.Fatal("a large webp cannot be downscaled and should be refused")
	} else if !strings.Contains(err.Error(), "webp") || !strings.Contains(err.Error(), "convert") {
		t.Fatalf("error = %v", err)
	}

	if _, err := PrepareBytes(Options{}, []byte("definitely not an image"), "image/png", "fake.png"); err == nil {
		t.Fatal("garbage should be refused")
	} else if !strings.Contains(err.Error(), "not a decodable image") {
		t.Fatalf("error = %v", err)
	}

	if _, err := PrepareBytes(Options{}, nil, "image/png", "empty.png"); err == nil {
		t.Fatal("an empty image should be refused")
	}
}

func TestPrepareBytesRewritesLargeImage(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, gradient(2400, 1200)); err != nil {
		t.Fatal(err)
	}
	out, err := PrepareBytes(Options{}, buf.Bytes(), "image/png", "wide.png")
	if err != nil {
		t.Fatal(err)
	}
	if !out.Changed || out.Size > DefaultMaxPayload {
		t.Fatalf("out = %+v", out)
	}
	if out.Width > DefaultMaxDimension || out.Height > DefaultMaxDimension {
		t.Fatalf("size = %dx%d", out.Width, out.Height)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(out.Data))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != out.Width || cfg.Height != out.Height {
		t.Fatalf("decoded %dx%d, reported %dx%d", cfg.Width, cfg.Height, out.Width, out.Height)
	}
}

func TestFitDimensions(t *testing.T) {
	cases := []struct {
		w, h, max, wantW, wantH int
	}{
		{4000, 2000, 1280, 1280, 640},
		{2000, 4000, 1280, 640, 1280},
		{800, 600, 1280, 800, 600},
		{1, 4000, 1280, 1, 1280},
	}
	for _, c := range cases {
		w, h := Fit(c.w, c.h, c.max)
		if w != c.wantW || h != c.wantH {
			t.Errorf("Fit(%d,%d) = %dx%d, want %dx%d", c.w, c.h, w, h, c.wantW, c.wantH)
		}
	}
}

func TestHasAlpha(t *testing.T) {
	opaque := gradient(64, 64)
	if hasAlpha(opaque) {
		t.Fatal("opaque image reported alpha")
	}
	transparent := gradient(64, 64)
	transparent.SetRGBA(3, 3, color.RGBA{1, 2, 3, 128})
	if !hasAlpha(transparent) {
		t.Fatal("transparent pixel missed")
	}
}
