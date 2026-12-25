// Package picture turns whatever people upload as a photo or a logo into a small square image
// without metadata.
package picture

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	scale "golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // registers the format

	"github.com/Moccilabs/pacetion/internal/platform/storage"
)

const (
	// MaxBytes and MaxPixels are what a picture may have before.
	MaxBytes  = 5 << 20
	MaxPixels = 40_000_000
	// Size is the length of the sides afterwards. Smaller pictures stay smaller.
	Size = 256

	// Keep is how long browsers may keep one. Its address has the ID, which a new one does not share.
	Keep = 365 * 24 * time.Hour

	quality = 88
)

var (
	// ErrFormat says that it is not a PNG, JPEG or WebP image, or a broken one.
	ErrFormat = errors.New("not a PNG, JPEG or WebP image")
	// ErrTooManyPixels says that opening it would take too much memory.
	ErrTooManyPixels = errors.New("more than 40 megapixels")
)

var (
	errFormat = &huma.ErrorDetail{Location: "body", Message: "choose a PNG, JPEG or WebP image"}
	errPixels = &huma.ErrorDetail{Location: "body", Message: "choose an image with at most 40 megapixels"}
)

const errInvalid = "This image can't be used."

// Receive reads an upload and returns what Shrink makes of it. The errors are answers.
func Receive(ctx context.Context, upload *storage.Upload) ([]byte, error) {
	body, err := upload.Body(MaxBytes)
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(body)
	if err != nil {
		return nil, storage.ExplainUpload(ctx, err)
	}
	small, err := Shrink(ctx, raw)
	switch {
	case errors.Is(err, ErrFormat):
		return nil, huma.Error422UnprocessableEntity(errInvalid, errFormat)
	case errors.Is(err, ErrTooManyPixels):
		return nil, huma.Error422UnprocessableEntity(errInvalid, errPixels)
	}
	return small, err
}

// Name returns what a picture from Receive is called in an export.
func Name(what string, image []byte) string {
	if http.DetectContentType(image) == "image/jpeg" {
		return what + ".jpg"
	}
	return what + ".png"
}

// turns lets one picture be open at a time: a progressive JPEG with MaxPixels takes about 600 MB
// while it is decoded, and 800 MB with four channels.
var turns = make(chan struct{}, 1)

// Shrink cuts the middle out of a picture and makes it small. The result is a JPEG, or a PNG if
// parts of it are transparent.
func Shrink(ctx context.Context, raw []byte) ([]byte, error) {
	// The header alone says how large it is, so that nobody can fill the memory with a small file.
	header, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || format != "png" && format != "jpeg" && format != "webp" || header.Width <= 0 || header.Height <= 0 {
		return nil, ErrFormat
	}
	if int64(header.Width)*int64(header.Height) > MaxPixels {
		return nil, ErrTooManyPixels
	}
	select {
	case turns <- struct{}{}:
		defer func() { <-turns }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, ErrFormat
	}
	small := square(decoded)
	if format == "jpeg" {
		small = upright(small, orientation(raw))
	}
	var out bytes.Buffer
	if small.Opaque() {
		err = jpeg.Encode(&out, small, &jpeg.Options{Quality: quality})
	} else {
		err = png.Encode(&out, small)
	}
	return out.Bytes(), err
}

// square returns the middle of a picture.
func square(from image.Image) *image.NRGBA {
	b := from.Bounds()
	side := min(b.Dx(), b.Dy())
	corner := image.Pt(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2)
	to := image.NewNRGBA(image.Rect(0, 0, min(side, Size), min(side, Size)))
	scale.CatmullRom.Scale(to, to.Bounds(), from, image.Rectangle{Min: corner, Max: corner.Add(image.Pt(side, side))}, draw.Src, nil)
	return to
}

// upright turns a photo the way the camera was held. orientation is the value from the Exif data,
// which is not in the result any more.
func upright(from *image.NRGBA, orientation int) *image.NRGBA {
	if orientation < 2 || orientation > 8 {
		return from
	}
	last := from.Bounds().Dx() - 1
	to := image.NewNRGBA(from.Bounds())
	for y := range last + 1 {
		for x := range last + 1 {
			// Where the pixel of the result is in the stored picture.
			sx, sy := x, y
			switch orientation {
			case 2:
				sx = last - x
			case 3:
				sx, sy = last-x, last-y
			case 4:
				sy = last - y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, last-x
			case 7:
				sx, sy = last-y, last-x
			case 8:
				sx, sy = last-y, x
			}
			to.SetNRGBA(x, y, from.NRGBAAt(sx, sy))
		}
	}
	return to
}

// orientation reads one number out of the Exif data of a JPEG: 1 to 8, or 0 when there is none.
func orientation(raw []byte) int {
	for r := raw[2:]; len(r) >= 4 && r[0] == 0xFF; {
		length := int(binary.BigEndian.Uint16(r[2:]))
		if r[1] == 0xDA || length < 2 || len(r) < 2+length { // the picture itself begins
			return 0
		}
		if exif, ok := bytes.CutPrefix(r[4:2+length], []byte("Exif\x00\x00")); ok && r[1] == 0xE1 {
			return exifOrientation(exif)
		}
		r = r[2+length:]
	}
	return 0
}

func exifOrientation(tiff []byte) int {
	var order binary.ByteOrder = binary.LittleEndian
	switch {
	case len(tiff) < 8:
		return 0
	case string(tiff[:2]) == "MM":
		order = binary.BigEndian
	}
	at := int64(order.Uint32(tiff[4:]))
	r := io.NewSectionReader(bytes.NewReader(tiff), at, int64(len(tiff)))
	var count uint16
	if binary.Read(r, order, &count) != nil {
		return 0
	}
	for range count {
		var entry struct {
			Tag, Type uint16
			Count     uint32
			Value     uint16
			_         uint16
		}
		if binary.Read(r, order, &entry) != nil {
			return 0
		}
		if entry.Tag == 0x0112 {
			return int(entry.Value)
		}
	}
	return 0
}
