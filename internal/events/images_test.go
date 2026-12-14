package events

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// testJPEG is a w×h JPEG, its left half red and its right half blue, carrying an EXIF block with
// GPS coordinates and orientation o (0 for none).
func testJPEG(t *testing.T, w, h, o int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{220, 30, 30, 255}
			if x >= w/2 {
				c = color.RGBA{30, 30, 220, 255}
			}
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	plain := buf.Bytes()

	// A little-endian TIFF: IFD0 with the orientation and a pointer to a GPS IFD holding a
	// latitude reference and a latitude of 55°40'34".
	le := binary.LittleEndian
	tiff := []byte("II\x2a\x00\x08\x00\x00\x00")
	entry := func(tag, typ uint16, count, value uint32) {
		tiff = le.AppendUint16(tiff, tag)
		tiff = le.AppendUint16(tiff, typ)
		tiff = le.AppendUint32(tiff, count)
		tiff = le.AppendUint32(tiff, value)
	}
	n := 1 // IFD0's entries
	if o != 0 {
		n = 2
	}
	gpsIFD := uint32(8 + 2 + n*12 + 4)
	tiff = le.AppendUint16(tiff, uint16(n))
	if o != 0 {
		entry(0x0112, 3, 1, uint32(o))
	}
	entry(0x8825, 4, 1, gpsIFD)
	tiff = le.AppendUint32(tiff, 0)
	if len(tiff) != int(gpsIFD) {
		t.Fatalf("GPS IFD at %d, want %d", len(tiff), gpsIFD)
	}
	rationals := uint32(int(gpsIFD) + 2 + 2*12 + 4)
	tiff = le.AppendUint16(tiff, 2)
	entry(0x0001, 2, 2, uint32('N')) // GPSLatitudeRef
	entry(0x0002, 5, 3, rationals)   // GPSLatitude
	tiff = le.AppendUint32(tiff, 0)
	for _, v := range []uint32{55, 1, 40, 1, 34, 1} {
		tiff = le.AppendUint32(tiff, v)
	}

	app1 := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xFF, 0xE1}
	seg = binary.BigEndian.AppendUint16(seg, uint16(len(app1)+2))
	seg = append(seg, app1...)
	out := append([]byte{}, plain[:2]...)
	out = append(out, seg...)
	return append(out, plain[2:]...)
}

func TestSaveImageDropsEXIFAndScales(t *testing.T) {
	upload := testJPEG(t, 2400, 1200, 0)
	if !bytes.Contains(upload, []byte("Exif")) {
		t.Fatal("the test JPEG has no EXIF")
	}
	if _, err := jpeg.Decode(bytes.NewReader(upload)); err != nil {
		t.Fatalf("the test JPEG doesn't decode: %v", err)
	}
	dir := t.TempDir()
	name, err := saveImage(dir, bytes.NewReader(upload))
	if err != nil {
		t.Fatal(err)
	}
	if !imageName.MatchString(name) || filepath.Ext(name) != ".jpg" {
		t.Errorf("stored as %q", name)
	}
	stored, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte("Exif")) || hasSegment(stored, 0xE1) {
		t.Error("the stored image still has EXIF")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(stored))
	if err != nil || format != "jpeg" {
		t.Fatalf("stored image: %s, %v", format, err)
	}
	if cfg.Width != MaxImageWidth || cfg.Height != 800 {
		t.Errorf("stored %d×%d, want %d×800", cfg.Width, cfg.Height, MaxImageWidth)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("%d files in the image directory, want 1", len(entries))
	}
}

// hasSegment reports whether the JPEG data has a segment with marker before its image data.
func hasSegment(data []byte, marker byte) bool {
	for i := 2; i+4 <= len(data) && data[i] == 0xFF && data[i+1] != 0xDA; {
		if data[i+1] == marker {
			return true
		}
		i += 2 + int(binary.BigEndian.Uint16(data[i+2:]))
	}
	return false
}

func TestSaveImageTurnsUpright(t *testing.T) {
	// Orientation 6: the camera was turned a quarter clockwise, so the stored image is too.
	dir := t.TempDir()
	name, err := saveImage(dir, bytes.NewReader(testJPEG(t, 40, 20, 6)))
	if err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open(filepath.Join(dir, name))
	defer func() { _ = f.Close() }()
	img, err := jpeg.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 20 || b.Dy() != 40 {
		t.Fatalf("stored %v, want 20×40", b)
	}
	// The red left half is now the top.
	if r, _, bl, _ := img.At(10, 5).RGBA(); r < bl {
		t.Errorf("top is not red: %v", img.At(10, 5))
	}
	if r, _, bl, _ := img.At(10, 35).RGBA(); r > bl {
		t.Errorf("bottom is not blue: %v", img.At(10, 35))
	}
}

func TestSaveImageKeepsPNG(t *testing.T) {
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 10, 10)))
	name, err := saveImage(t.TempDir(), &buf)
	if err != nil || filepath.Ext(name) != ".png" {
		t.Errorf("PNG stored as %q, %v", name, err)
	}
}

func TestSaveImageRefuses(t *testing.T) {
	dir := t.TempDir()
	for what, data := range map[string][]byte{
		"text":           []byte("hello, this is not an image"),
		"truncated JPEG": testJPEG(t, 50, 50, 0)[:300],
		"svg":            []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"empty":          nil,
		"html as a .jpg": []byte("<html><script>alert(1)</script></html>"),
	} {
		if _, err := saveImage(dir, bytes.NewReader(data)); !errors.Is(err, ErrNotImage) {
			t.Errorf("%s: %v", what, err)
		}
	}
	big := make([]byte, MaxImageBytes+1)
	if _, err := saveImage(dir, bytes.NewReader(big)); !errors.Is(err, ErrImageTooBig) {
		t.Errorf("too big: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("refused uploads left %d files", len(entries))
	}
}
