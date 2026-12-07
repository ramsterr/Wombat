// Package media prepares images for model attachment in bounded memory.
//
// Every ingestion point (read, browser screenshots, image search, MCP images,
// and user attachments) sends images through PreparePath or PrepareBytes. Both
// inspect the header before decoding, refuse images that would need more memory
// than a small machine can spare, downscale to a bounded long side, and
// re-encode to a bounded payload. Decode, resize, and encode are serialized by
// a process-wide semaphore so parallel read-only tools cannot stack several
// full-size bitmaps at once.
package media

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

const (
	// DefaultMaxDimension is the longest side of a prepared image.
	DefaultMaxDimension = 1280
	// DefaultMaxPayload is the encoded size budget of a prepared image.
	DefaultMaxPayload = 2 << 20
	// MaxSourceBytes caps an encoded image read from disk or the network.
	MaxSourceBytes = 24 << 20
	// DefaultMaxDecodedBytes caps the bitmap a single decode may allocate.
	// Four bytes per pixel is the worst case for RGBA.
	DefaultMaxDecodedBytes = 96 << 20
)

// Sentinel errors let callers decide how strict to be. An oversized decode is
// a hard failure; a format this package cannot decode is left to the provider
// when the caller can still attach it as-is.
var (
	ErrSourceTooLarge    = errors.New("image source exceeds the size limit")
	ErrDecodeTooLarge    = errors.New("image is too large to decode safely")
	ErrUnsupportedFormat = errors.New("image format cannot be downscaled")
)

// Options tune preparation. Zero values select the defaults above.
type Options struct {
	// Dir receives derived files. Empty means the per-user temp directory.
	Dir string
	// MaxDimension is the longest side of the result.
	MaxDimension int
	// MaxPayload is the encoded size budget of the result.
	MaxPayload int
	// MaxDecodedBytes is the largest bitmap one decode may allocate.
	MaxDecodedBytes int
}

func (o Options) dim() int {
	if o.MaxDimension > 0 {
		return o.MaxDimension
	}
	return DefaultMaxDimension
}

func (o Options) payload() int {
	if o.MaxPayload > 0 {
		return o.MaxPayload
	}
	return DefaultMaxPayload
}

func (o Options) decodedLimit() int64 {
	if o.MaxDecodedBytes > 0 {
		return int64(o.MaxDecodedBytes)
	}
	return DefaultMaxDecodedBytes
}

// Prepared is an image that is safe to attach. Either Path or Data holds the
// bytes, depending on how the image entered the process.
type Prepared struct {
	Path          string
	Data          []byte
	MIME          string
	Width, Height int
	Size          int64
	// Note describes a transformation, such as a downscale.
	Note string
	// Changed reports that the bytes differ from the input.
	Changed bool
}

// decodeSlot makes decode, resize, and encode a single-at-a-time operation for
// the whole process. On a small machine two concurrent 20 MP decodes are
// already enough to run out of memory, even when each one is under its budget.
var (
	decodeSlot    = make(chan struct{}, 1)
	decodesActive atomic.Int32
	decodesPeak   atomic.Int32
)

func enterDecode() {
	decodeSlot <- struct{}{}
	n := decodesActive.Add(1)
	for {
		peak := decodesPeak.Load()
		if n <= peak || decodesPeak.CompareAndSwap(peak, n) {
			return
		}
	}
}

func leaveDecode() {
	decodesActive.Add(-1)
	<-decodeSlot
}

func resetDecodeStats() {
	decodesActive.Store(0)
	decodesPeak.Store(0)
}

func decodeStats() (active, peak int32) {
	return decodesActive.Load(), decodesPeak.Load()
}

type imageInfo struct {
	format        string
	mime          string
	width         int
	height        int
	bytesPerPixel int
	decodable     bool
}

// PreparePath prepares the image at path. A file that is already small enough
// is returned untouched; otherwise a downscaled copy is written under
// opts.Dir and Path points at it.
func PreparePath(opts Options, path, mime string) (Prepared, error) {
	name := filepath.Base(path)
	st, err := os.Stat(path)
	if err != nil {
		return Prepared{}, err
	}
	if st.Size() > MaxSourceBytes {
		return Prepared{}, fmt.Errorf("%s is %s; the largest image source is %s: %w", name, HumanBytes(st.Size()), HumanBytes(MaxSourceBytes), ErrSourceTooLarge)
	}
	info, err := inspectPath(path, mime)
	if err != nil {
		return Prepared{}, fmt.Errorf("%s: %w", name, err)
	}
	if info.passThrough(st.Size(), opts) {
		return Prepared{Path: path, MIME: info.mime, Width: info.width, Height: info.height, Size: st.Size()}, nil
	}
	if !info.decodable {
		return Prepared{}, fmt.Errorf("%s is a %dx%d %s image, which cannot be downscaled here; convert it to PNG or JPEG and retry: %w", name, info.width, info.height, info.mime, ErrUnsupportedFormat)
	}
	if err := opts.checkDecoded(info, name); err != nil {
		return Prepared{}, err
	}

	enterDecode()
	defer leaveDecode()

	data, err := os.ReadFile(path)
	if err != nil {
		return Prepared{}, fmt.Errorf("%s: %w", name, err)
	}
	out, outMIME, width, height, err := resizeAndEncode(opts, data, info, name)
	if err != nil {
		return Prepared{}, err
	}
	dst, err := writePrepared(opts.Dir, out, outMIME)
	if err != nil {
		return Prepared{}, fmt.Errorf("%s: %w", name, err)
	}
	return Prepared{
		Path:    dst,
		MIME:    outMIME,
		Width:   width,
		Height:  height,
		Size:    int64(len(out)),
		Note:    downscaleNote(info, width, height, outMIME, len(out)),
		Changed: true,
	}, nil
}

// PrepareBytes prepares an image that already lives in memory, such as a
// browser screenshot or an MCP image. The result is returned in Data and is
// never written to disk.
func PrepareBytes(opts Options, data []byte, mime, name string) (Prepared, error) {
	if name == "" {
		name = "image"
	}
	if len(data) == 0 {
		return Prepared{}, fmt.Errorf("%s is empty", name)
	}
	if len(data) > MaxSourceBytes {
		return Prepared{}, fmt.Errorf("%s is %s; the largest image source is %s: %w", name, HumanBytes(int64(len(data))), HumanBytes(MaxSourceBytes), ErrSourceTooLarge)
	}
	info, err := inspectBytes(data, mime)
	if err != nil {
		return Prepared{}, fmt.Errorf("%s: %w", name, err)
	}
	if info.passThrough(int64(len(data)), opts) {
		return Prepared{Data: data, MIME: info.mime, Width: info.width, Height: info.height, Size: int64(len(data))}, nil
	}
	if !info.decodable {
		return Prepared{}, fmt.Errorf("%s is a %dx%d %s image, which cannot be downscaled here; convert it to PNG or JPEG and retry", name, info.width, info.height, info.mime)
	}
	if err := opts.checkDecoded(info, name); err != nil {
		return Prepared{}, err
	}

	enterDecode()
	defer leaveDecode()

	out, outMIME, width, height, err := resizeAndEncode(opts, data, info, name)
	if err != nil {
		return Prepared{}, err
	}
	return Prepared{
		Data:    out,
		MIME:    outMIME,
		Width:   width,
		Height:  height,
		Size:    int64(len(out)),
		Note:    downscaleNote(info, width, height, outMIME, len(out)),
		Changed: true,
	}, nil
}

func (o Options) checkDecoded(info imageInfo, name string) error {
	bpp := info.bytesPerPixel
	if bpp <= 0 {
		bpp = 4
	}
	need := int64(info.width) * int64(info.height) * int64(bpp)
	if need <= o.decodedLimit() {
		return nil
	}
	return fmt.Errorf("%s is %dx%d, which needs about %s of memory to decode at once (limit %s); resize it to a smaller image first: %w", name, info.width, info.height, HumanBytes(need), HumanBytes(o.decodedLimit()), ErrDecodeTooLarge)
}

// passThrough reports whether the image can be attached without touching its
// pixels: already small in both dimensions and, for formats the standard
// library can decode, already under the encoded payload budget. Formats that
// cannot be decoded still pass through when their header shows small
// dimensions, so existing WebP and BMP attachments keep working.
func (i imageInfo) passThrough(size int64, opts Options) bool {
	if i.width <= 0 || i.height <= 0 {
		return false
	}
	if i.width > opts.dim() || i.height > opts.dim() {
		return false
	}
	if i.decodable {
		return size <= int64(opts.payload())
	}
	return size <= MaxSourceBytes
}

func inspectPath(path, fallbackMIME string) (imageInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return imageInfo{}, err
	}
	cfg, format, err := image.DecodeConfig(f)
	_ = f.Close()
	if err == nil {
		return infoFor(format, cfg, fallbackMIME), nil
	}
	head, err := readHead(path, 64)
	if err != nil {
		return imageInfo{}, err
	}
	return sniff(head, fallbackMIME)
}

func inspectBytes(data []byte, fallbackMIME string) (imageInfo, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err == nil {
		return infoFor(format, cfg, fallbackMIME), nil
	}
	head := data
	if len(head) > 64 {
		head = head[:64]
	}
	return sniff(head, fallbackMIME)
}

func infoFor(format string, cfg image.Config, fallbackMIME string) imageInfo {
	mime := mimeForFormat(format)
	if mime == "" {
		mime = normalizeMIME(fallbackMIME)
	}
	return imageInfo{format: format, mime: mime, width: cfg.Width, height: cfg.Height, bytesPerPixel: bytesPerPixel(cfg.ColorModel), decodable: true}
}

func bytesPerPixel(model color.Model) int {
	switch model {
	case color.RGBA64Model, color.NRGBA64Model, color.Gray16Model:
		return 8
	case color.GrayModel:
		return 1
	}
	if _, ok := model.(color.Palette); ok {
		return 1
	}
	return 4
}

func readHead(path string, n int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	head := make([]byte, n)
	got, err := f.Read(head)
	if err != nil && got == 0 {
		return nil, err
	}
	return head[:got], nil
}

// sniff reads dimensions from the header of formats the standard library
// cannot decode. It reports the detected MIME type even when the dimensions
// cannot be read, so callers can give a precise error.
func sniff(head []byte, fallbackMIME string) (imageInfo, error) {
	width, height, mime, recognized := sniffDimensions(head)
	if recognized {
		return imageInfo{mime: mime, width: width, height: height}, nil
	}
	if mime != "" {
		return imageInfo{}, fmt.Errorf("%s image has no readable dimensions; convert it to PNG or JPEG: %w", mime, ErrUnsupportedFormat)
	}
	fallback := normalizeMIME(fallbackMIME)
	if fallback == "" || fallback == "application/octet-stream" {
		fallback = "unknown"
	}
	return imageInfo{}, fmt.Errorf("not a decodable image (%s); supported formats are PNG, JPEG, and GIF, with WebP and BMP size-checked: %w", fallback, ErrUnsupportedFormat)
}

// sniffDimensions understands the WebP and BMP containers, which the standard
// library cannot decode but whose dimensions are cheap to read.
func sniffDimensions(b []byte) (width, height int, mime string, ok bool) {
	if len(b) >= 30 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP" {
		mime = "image/webp"
		switch string(b[12:16]) {
		case "VP8X":
			return int(le24(b[24:27])) + 1, int(le24(b[27:30])) + 1, mime, true
		case "VP8 ":
			if b[23] == 0x9d && b[24] == 0x01 && b[25] == 0x2a {
				w := int(binary.LittleEndian.Uint16(b[26:28]) & 0x3fff)
				h := int(binary.LittleEndian.Uint16(b[28:30]) & 0x3fff)
				if w > 0 && h > 0 {
					return w, h, mime, true
				}
			}
		case "VP8L":
			if b[20] == 0x2f {
				bits := binary.LittleEndian.Uint32(b[21:25])
				return int(bits&0x3fff) + 1, int((bits>>14)&0x3fff) + 1, mime, true
			}
		}
		return 0, 0, mime, false
	}
	if len(b) >= 26 && b[0] == 'B' && b[1] == 'M' {
		mime = "image/bmp"
		header := binary.LittleEndian.Uint32(b[14:18])
		if header == 12 {
			width = int(binary.LittleEndian.Uint16(b[18:20]))
			height = int(binary.LittleEndian.Uint16(b[20:22]))
		} else {
			width = int(int32(binary.LittleEndian.Uint32(b[18:22])))
			height = int(int32(binary.LittleEndian.Uint32(b[22:26])))
			if height < 0 {
				height = -height
			}
		}
		if width > 0 && height > 0 {
			return width, height, mime, true
		}
		return 0, 0, mime, false
	}
	return 0, 0, "", false
}

// resizeAndEncode decodes data and returns bytes under the payload budget.
// The caller must hold decodeSlot.
func resizeAndEncode(opts Options, data []byte, info imageInfo, name string) ([]byte, string, int, int, error) {
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", 0, 0, fmt.Errorf("cannot decode %s: %w", info.mime, err)
	}
	srcW, srcH := img.Bounds().Dx(), img.Bounds().Dy()
	if err := opts.checkDecoded(info, name); err != nil {
		return nil, "", 0, 0, err
	}
	width, height := Fit(srcW, srcH, opts.dim())
	if width != srcW || height != srcH {
		img = boxResize(img, width, height)
	}
	preferPNG := format == "png" || format == "gif" || hasAlpha(img)
	out, outMIME, outW, outH, err := encodeWithin(img, opts.payload(), preferPNG)
	if err != nil {
		return nil, "", 0, 0, fmt.Errorf("%s: %w", name, err)
	}
	return out, outMIME, outW, outH, nil
}

// encodeWithin encodes img under maxPayload, shrinking it a little at a time
// when the first attempt is too big.
func encodeWithin(img image.Image, maxPayload int, preferPNG bool) (out []byte, mime string, width, height int, err error) {
	bounds := img.Bounds()
	width, height = bounds.Dx(), bounds.Dy()
	best := 0
	for attempt := 0; attempt < 7; attempt++ {
		if attempt > 0 {
			width = width * 4 / 5
			height = height * 4 / 5
			if width < 64 || height < 64 {
				break
			}
			img = boxResize(img, width, height)
		}
		if preferPNG {
			if data, err := encodePNG(img); err == nil {
				if len(data) <= maxPayload {
					return data, "image/png", width, height, nil
				}
				best = len(data)
			}
		}
		for _, quality := range []int{85, 72} {
			if data, err := encodeJPEG(img, quality); err == nil {
				if len(data) <= maxPayload {
					return data, "image/jpeg", width, height, nil
				}
				best = len(data)
			}
		}
	}
	if best == 0 {
		return nil, "", 0, 0, fmt.Errorf("could not encode the image under %s", HumanBytes(int64(maxPayload)))
	}
	return nil, "", 0, 0, fmt.Errorf("the smallest encoding is %s, over the %s budget; resize the image first", HumanBytes(int64(best)), HumanBytes(int64(maxPayload)))
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encodeJPEG(img image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// hasAlpha reports whether the image has any pixel that is not fully opaque.
func hasAlpha(img image.Image) bool {
	switch p := img.(type) {
	case *image.RGBA:
		for i := 3; i < len(p.Pix); i += 4 {
			if p.Pix[i] != 0xff {
				return true
			}
		}
		return false
	case *image.NRGBA:
		for i := 3; i < len(p.Pix); i += 4 {
			if p.Pix[i] != 0xff {
				return true
			}
		}
		return false
	case *image.Paletted:
		for _, c := range p.Palette {
			if _, _, _, a := c.RGBA(); a != 0xffff {
				return true
			}
		}
		return false
	}
	b := img.Bounds()
	stepX := max(1, b.Dx()/32)
	stepY := max(1, b.Dy()/32)
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0xffff {
				return true
			}
		}
	}
	return false
}

// Fit scales a box to fit maxSide on its long side, never enlarging it.
func Fit(w, h, maxSide int) (int, int) {
	if w <= 0 || h <= 0 {
		return w, h
	}
	if w <= maxSide && h <= maxSide {
		return w, h
	}
	if w >= h {
		return maxSide, max(1, int(float64(h)*float64(maxSide)/float64(w)+0.5))
	}
	return max(1, int(float64(w)*float64(maxSide)/float64(h)+0.5)), maxSide
}

// boxResize averages the source area behind each destination pixel. It is a
// small, dependency-free filter that looks far better than nearest-neighbor
// on screenshots and photos.
func boxResize(src image.Image, w, h int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0 := b.Min.Y + y*sh/h
		y1 := b.Min.Y + (y+1)*sh/h
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < w; x++ {
			x0 := b.Min.X + x*sw/w
			x1 := b.Min.X + (x+1)*sw/w
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var r, g, bl, a, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					c := color.RGBAModel.Convert(src.At(sx, sy)).(color.RGBA)
					r += uint64(c.R)
					g += uint64(c.G)
					bl += uint64(c.B)
					a += uint64(c.A)
					n++
				}
			}
			if n == 0 {
				n = 1
			}
			dst.SetRGBA(x, y, color.RGBA{uint8(r / n), uint8(g / n), uint8(bl / n), uint8(a / n)})
		}
	}
	return dst
}

// writePrepared stores derived bytes under dir, named by content so repeated
// preparation of the same image reuses one file.
func writePrepared(dir string, data []byte, mime string) (string, error) {
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "wombat-images")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	sum := sha1.Sum(data)
	dst := filepath.Join(dir, "image-"+hex.EncodeToString(sum[:8])+ExtForMIME(mime))
	if _, err := os.Stat(dst); err == nil {
		return dst, nil
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		return "", err
	}
	return dst, nil
}

func downscaleNote(info imageInfo, width, height int, mime string, size int) string {
	return fmt.Sprintf("downscaled from %dx%d to %dx%d (%s %s)", info.width, info.height, width, height, HumanBytes(int64(size)), strings.TrimPrefix(mime, "image/"))
}

func mimeForFormat(format string) string {
	switch format {
	case "png":
		return "image/png"
	case "jpeg":
		return "image/jpeg"
	case "gif":
		return "image/gif"
	}
	return ""
}

// ExtForMIME returns a file extension for an image MIME type.
func ExtForMIME(mime string) string {
	switch strings.ToLower(mime) {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/bmp":
		return ".bmp"
	default:
		return ".png"
	}
}

// HumanBytes formats a byte count for error messages and notes.
func HumanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func normalizeMIME(mime string) string {
	m := strings.ToLower(strings.TrimSpace(mime))
	if i := strings.IndexByte(m, ';'); i >= 0 {
		m = strings.TrimSpace(m[:i])
	}
	return m
}

func le24(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16
}
