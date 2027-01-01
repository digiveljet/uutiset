package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Kitty graphics protocol, which libghostty implements.

const (
	imageID = 7001
	queryID = 7002
)

// graphicsQuery asks whether the terminal can show images. Terminals that
// cannot simply ignore it.
var graphicsQuery = fmt.Sprintf("\x1b_Gi=%d,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\", queryID)

var deleteImage = fmt.Sprintf("\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", imageID)

func decodeImage(raw []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width*cfg.Height > 50_000_000 {
		return nil, errors.New("unusable image size")
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	return img, err
}

// fitCells returns the largest cell box within maxCols x maxRows that keeps
// the picture's proportions.
func fitCells(img image.Image, maxCols, maxRows int, cellW, cellH float64) (cols, rows int) {
	b := img.Bounds()
	aspect := float64(b.Dx()) / float64(b.Dy())
	cols = maxCols
	rows = int(float64(cols)*cellW/aspect/cellH + 0.5)
	if rows > maxRows {
		rows = maxRows
		cols = int(float64(rows)*cellH*aspect/cellW + 0.5)
	}
	return max(1, min(cols, maxCols)), max(1, rows)
}

// placeImage scales the image to the cell box and returns the escape sequence
// that draws it at the cursor without moving the cursor.
func placeImage(img image.Image, cols, rows int, cellW, cellH float64) (string, error) {
	w, h := int(float64(cols)*cellW), int(float64(rows)*cellH)
	if b := img.Bounds(); w > b.Dx() {
		// Never upscale here; the terminal stretches to the cell box.
		w, h = b.Dx(), b.Dy()
	}
	dst := image.NewRGBA(image.Rect(0, 0, max(1, w), max(1, h)))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, dst); err != nil {
		return "", err
	}

	data := base64.StdEncoding.EncodeToString(buf.Bytes())
	var sb strings.Builder
	const chunk = 4096
	for first := true; len(data) > 0; first = false {
		n := min(chunk, len(data))
		more := 0
		if n < len(data) {
			more = 1
		}
		if first {
			fmt.Fprintf(&sb, "\x1b_Ga=T,f=100,i=%d,p=1,c=%d,r=%d,C=1,q=2,m=%d;", imageID, cols, rows, more)
		} else {
			fmt.Fprintf(&sb, "\x1b_Gm=%d,q=2;", more)
		}
		sb.WriteString(data[:n])
		sb.WriteString("\x1b\\")
		data = data[n:]
	}
	return sb.String(), nil
}
