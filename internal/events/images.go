package events

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // decodes WebP uploads
)

const (
	// MaxImageBytes is the largest image upload.
	MaxImageBytes = 10 << 20
	// MaxImageWidth is the widest an image is kept; wider ones are scaled down.
	MaxImageWidth = 1600
	// maxImagePixels refuses images that would take too much memory to decode.
	maxImagePixels = 50_000_000
)

// uploadReadTimeout is how long the editor's form, with its image, may take to arrive: a 10 MB
// photo from a phone takes over 40s at 2 Mbit/s, longer than the server's ReadTimeout allows
// every other request. A variable so that tests can shorten it.
var uploadReadTimeout = 5 * time.Minute

// uploadRespondTime is how long the editor has to answer once its form has arrived: the server's
// WriteTimeout runs from the request's headers, so it is pushed out past uploadReadTimeout.
const uploadRespondTime = 30 * time.Second

// ErrNotImage is an upload that isn't a JPEG, PNG or WebP image.
var ErrNotImage = errors.New("that isn't a JPEG, PNG or WebP image")

// ErrImageTooBig is an upload over MaxImageBytes.
var ErrImageTooBig = fmt.Errorf("images can be up to %d MB", MaxImageBytes>>20)

// imageName is the name of a stored image: random, with the extension of its format.
var imageName = regexp.MustCompile(`^[0-9a-f]{32}\.(jpg|png)$`)

// saveImage decodes the image in r, turns it upright, scales it to at most MaxImageWidth wide and
// re-encodes it into dir under a new random name, which it returns. Re-encoding keeps nothing of
// the upload but its pixels: no EXIF, so no GPS coordinates.
func saveImage(dir string, r io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxImageBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > MaxImageBytes {
		return "", ErrImageTooBig
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png" && format != "webp") {
		return "", ErrNotImage
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxImagePixels {
		return "", fmt.Errorf("%w: %d×%d is too many pixels", ErrNotImage, cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", ErrNotImage
	}
	if format == "jpeg" {
		img = orient(img, jpegOrientation(data))
	}
	img = fitWidth(img, MaxImageWidth)

	var out bytes.Buffer
	ext := ".jpg"
	if format == "png" {
		// PNGs are often drawings or screenshots, with sharp edges or transparency.
		ext = ".png"
		err = png.Encode(&out, img)
	} else {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 85})
	}
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	name := hex.EncodeToString(b) + ext
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(out.Bytes()); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp.Name(), 0o640); err != nil {
		return "", err
	}
	return name, os.Rename(tmp.Name(), filepath.Join(dir, name))
}

// fitWidth is img scaled down to at most width wide, or img when it fits.
func fitWidth(img image.Image, width int) image.Image {
	b := img.Bounds()
	if b.Dx() <= width {
		return img
	}
	height := max(1, b.Dy()*width/b.Dx())
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}

// orient turns img upright, as EXIF orientation o (1 to 8) says a viewer would show it.
func orient(img image.Image, o int) image.Image {
	if o < 2 || o > 8 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(src, src.Bounds(), img, b.Min, draw.Src)
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range h {
		for x := range w {
			var dx, dy int
			switch o {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			copy(dst.Pix[dy*dst.Stride+dx*4:dy*dst.Stride+dx*4+4], src.Pix[y*src.Stride+x*4:y*src.Stride+x*4+4])
		}
	}
	return dst
}

// jpegOrientation is the EXIF orientation of the JPEG in data, 1 (upright) when it has none.
func jpegOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xFF {
			return 1
		}
		marker := data[i+1]
		if marker == 0xDA || marker == 0xD9 { // the image data starts: no more metadata
			return 1
		}
		n := int(binary.BigEndian.Uint16(data[i+2:]))
		if n < 2 || i+2+n > len(data) {
			return 1
		}
		seg := data[i+4 : i+2+n]
		if marker == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiffOrientation(seg[6:])
		}
		i += 2 + n
	}
	return 1
}

// tiffOrientation is the Orientation tag of IFD0 in the TIFF header t, 1 without one.
func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	ifd := int(order.Uint32(t[4:]))
	if ifd < 8 || ifd+2 > len(t) {
		return 1
	}
	count := int(order.Uint16(t[ifd:]))
	for e := range count {
		at := ifd + 2 + e*12
		if at+12 > len(t) {
			return 1
		}
		if order.Uint16(t[at:]) == 0x0112 && order.Uint16(t[at+2:]) == 3 { // Orientation, SHORT
			if o := int(order.Uint16(t[at+8:])); o >= 1 && o <= 8 {
				return o
			}
			return 1
		}
	}
	return 1
}

// image serves /events/images/{name}: the stored images, under names that never change.
func (a *App) image(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !imageName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(filepath.Join(a.imageDir(), name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		a.fail(w, r, "serving an image", err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

// imageDir is where the app keeps its images.
func (a *App) imageDir() string {
	return filepath.Join(a.deps.Data, "events", "images")
}

// removeImage deletes the stored image name unless an event still shows it.
func (a *App) removeImage(r *http.Request, name string) {
	if !imageName.MatchString(name) {
		return
	}
	used, err := a.repo.ImageInUse(r.Context(), name)
	if err != nil || used {
		return
	}
	if err := os.Remove(filepath.Join(a.imageDir(), name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		a.logger.WarnContext(r.Context(), "removing an image", "err", err)
	}
}
