package picture

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
	"time"
)

var (
	red, green, blue, white = color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 255, 0, 255}, color.NRGBA{0, 0, 255, 255}, color.NRGBA{255, 255, 255, 255}
)

// corners has another color in each quarter: red green / blue white.
func corners(width, height int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			m.SetNRGBA(x, y, [2][2]color.NRGBA{{red, green}, {blue, white}}[2*y/height][2*x/width])
		}
	}
	return m
}

func encoded(t *testing.T, encode func(w *bytes.Buffer) error) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := encode(&out); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func shrunk(t *testing.T, raw []byte) (image.Image, string) {
	t.Helper()
	small, err := Shrink(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	m, format, err := image.Decode(bytes.NewReader(small))
	if err != nil {
		t.Fatal(err)
	}
	return m, format
}

func near(a color.Color, b color.NRGBA) bool {
	r, g, bl, _ := a.RGBA()
	off := func(x uint32, y uint8) bool { d := int(x>>8) - int(y); return d < -40 || d > 40 }
	return !off(r, b.R) && !off(g, b.G) && !off(bl, b.B)
}

// wantCorners reads the quarters from left to right and from top to bottom.
func wantCorners(t *testing.T, m image.Image, want ...color.NRGBA) {
	t.Helper()
	side := m.Bounds().Dx()
	for n, at := range []image.Point{{side / 8, side / 8}, {side * 7 / 8, side / 8}, {side / 8, side * 7 / 8}, {side * 7 / 8, side * 7 / 8}} {
		if got := m.At(at.X, at.Y); !near(got, want[n]) {
			t.Errorf("corner %d is %v, want %v", n, got, want[n])
		}
	}
}

func withOrientation(raw []byte, order binary.AppendByteOrder, value uint16) []byte {
	exif := []byte("Exif\x00\x00II\x2a\x00")
	if order == binary.AppendByteOrder(binary.BigEndian) {
		exif = []byte("Exif\x00\x00MM\x00\x2a")
	}
	exif = order.AppendUint32(exif, 8)
	exif = order.AppendUint16(exif, 2)
	for _, entry := range [][2]uint16{{0x010F, 7}, {0x0112, value}} {
		exif = order.AppendUint16(exif, entry[0])
		exif = order.AppendUint16(exif, 3)
		exif = order.AppendUint32(exif, 1)
		exif = order.AppendUint16(exif, entry[1])
		exif = order.AppendUint16(exif, 0)
	}
	segment := binary.BigEndian.AppendUint16([]byte{0xFF, 0xE1}, uint16(len(exif)+2))
	return bytes.Join([][]byte{raw[:2], segment, exif, raw[2:]}, nil)
}

// E08-REQ-09
func TestShrink(t *testing.T) {
	wide := image.NewNRGBA(image.Rect(0, 0, 900, 300)) // green, with red at both ends
	for y := range 300 {
		for x := range 900 {
			wide.SetNRGBA(x, y, green)
			if x < 290 || x > 610 {
				wide.SetNRGBA(x, y, red)
			}
		}
	}
	m, format := shrunk(t, encoded(t, func(w *bytes.Buffer) error { return png.Encode(w, wide) }))
	if m.Bounds() != image.Rect(0, 0, Size, Size) || format != "jpeg" {
		t.Errorf("a %s of %v", format, m.Bounds())
	}
	wantCorners(t, m, green, green, green, green)

	small, format := shrunk(t, encoded(t, func(w *bytes.Buffer) error {
		c := corners(20, 30)
		c.SetNRGBA(0, 10, color.NRGBA{})
		return png.Encode(w, c)
	}))
	if small.Bounds().Dx() != 20 || small.Bounds().Dy() != 20 || format != "png" {
		t.Errorf("a small one with a transparent part is a %s of %v", format, small.Bounds())
	}
	if _, _, _, alpha := small.At(0, 5).RGBA(); alpha != 0 {
		t.Error("the transparent part is gone")
	}
}

func TestOrientation(t *testing.T) {
	raw := encoded(t, func(w *bytes.Buffer) error { return jpeg.Encode(w, corners(400, 400), &jpeg.Options{Quality: 95}) })
	for value, want := range map[uint16][]color.NRGBA{
		0: {red, green, blue, white}, 1: {red, green, blue, white}, 2: {green, red, white, blue}, 3: {white, blue, green, red}, 4: {blue, white, red, green},
		5: {red, blue, green, white}, 6: {blue, red, white, green}, 7: {white, green, blue, red}, 8: {green, white, red, blue}, 9: {red, green, blue, white},
	} {
		for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
			m, _ := shrunk(t, withOrientation(raw, order, value))
			t.Logf("orientation %d, %v", value, order)
			wantCorners(t, m, want...)
		}
	}
	// Broken metadata is no reason to refuse a photo, or to crash.
	photo := withOrientation(raw, binary.BigEndian, 6)
	for n := 2; n < 60; n++ {
		_ = orientation(photo[:n])
		broken := bytes.Clone(photo)
		for i := n; i < 60; i++ {
			broken[i] = 0xFF
		}
		_ = orientation(broken)
	}
}

func TestRefusedPictures(t *testing.T) {
	animated := encoded(t, func(w *bytes.Buffer) error { return gif.Encode(w, corners(4, 4), nil) })
	good := encoded(t, func(w *bytes.Buffer) error { return png.Encode(w, corners(400, 400)) })
	for name, raw := range map[string][]byte{"gif": animated, "text": []byte("hello"), "empty": nil, "half": good[:len(good)/2]} {
		if _, err := Shrink(t.Context(), raw); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Only one at a time is in the memory.
	turns <- struct{}{}
	defer func() { <-turns }()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := Shrink(ctx, good); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a second one: %v", err)
	}
}
