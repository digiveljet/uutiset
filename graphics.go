package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"slices"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Kitty graphics protocol, which libghostty implements.

const (
	imageID = 7001
	queryID = 7002

	defaultCellW, defaultCellH = 8, 17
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
	// The side limit is for shrink, whose strips grow with the square of the width.
	if cfg.Width < 1 || cfg.Height < 1 || max(cfg.Width, cfg.Height) > 20_000 || cfg.Width*cfg.Height > 50_000_000 {
		return nil, errors.New("unusable image size")
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	return shrink(img), nil
}

// shrink keeps what halftone can use: gray, and not many more pixels than a
// large window has dots. A full photo can take over 50 MB. It works in strips,
// because the scalers in x/image need even more memory than the photo.
func shrink(img image.Image) *image.Gray {
	b := img.Bounds()
	n := max(1, max(b.Dx(), b.Dy())/1000) // n x n pixels become one
	small := image.NewGray(image.Rect(0, 0, max(1, b.Dx()/n), max(1, b.Dy()/n)))
	strip := image.NewRGBA(image.Rect(0, 0, max(b.Dx(), n), n))
	for y := range small.Rect.Dy() {
		draw.Draw(strip, strip.Rect, image.White, image.Point{}, draw.Src) // for transparent logos
		draw.Draw(strip, strip.Rect, img, image.Pt(b.Min.X, b.Min.Y+y*n), draw.Over)
		for x := range small.Rect.Dx() {
			sum := 0
			for i := range n * n {
				c := strip.RGBAAt(x*n+i%n, i/n)
				sum += 299*int(c.R) + 587*int(c.G) + 114*int(c.B)
			}
			small.Pix[y*small.Stride+x] = uint8(sum / (1000 * n * n))
		}
	}
	return small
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

// halftone redraws img as a screen of light dots on near-black. Each dot fills
// a pitch x pitch square and grows with the brightness under it.
func halftone(img image.Image, w, h, pitch int) *image.Paletted {
	cols, rows := max(1, w/pitch), max(1, h/pitch)
	small := image.NewRGBA(image.Rect(0, 0, cols, rows))
	draw.Draw(small, small.Bounds(), image.White, image.Point{}, draw.Src) // for transparent logos
	draw.CatmullRom.Scale(small, small.Bounds(), img, img.Bounds(), draw.Over, nil)
	light := make([]uint8, cols*rows)
	var count [256]int
	for i := range light {
		light[i] = color.GrayModel.Convert(small.RGBAAt(i%cols, i/cols)).(color.Gray).Y
		count[light[i]]++
	}
	// Stretch the contrast, ignoring the darkest and brightest 2 %.
	lo, hi := 0, 255
	for n := count[lo]; n <= len(light)/50 && lo < 255; n += count[lo] {
		lo++
	}
	for n := count[hi]; n <= len(light)/50 && hi > lo; n += count[hi] {
		hi--
	}
	if hi-lo < 16 { // almost one shade, such as a small logo on white
		lo, hi = 0, 255
	}

	pal := make(color.Palette, 16)
	for i := range pal {
		mix := func(ink, paper int) uint8 { return uint8(ink + (paper-ink)*i/(len(pal)-1)) }
		pal[i] = color.RGBA{mix(12, 244), mix(12, 241), mix(12, 233), 255}
	}
	// Distance of each pixel from the middle of its square.
	dist := make([]float64, pitch*pitch)
	for i := range dist {
		mid := float64(pitch-1) / 2
		dist[i] = math.Hypot(float64(i%pitch)-mid, float64(i/pitch)-mid)
	}
	near, far := slices.Min(dist), slices.Max(dist)

	out := image.NewPaletted(image.Rect(0, 0, cols*pitch, rows*pitch), pal)
	for i, l := range light {
		v := float64(int(l)-lo) / float64(hi-lo)
		radius := near + math.Pow(max(0, min(v, 1)), 1.2)*(far+1-near)
		for j, d := range dist {
			edge := max(0, min(radius-d, 1))
			x, y := i%cols*pitch+j%pitch, i/cols*pitch+j/pitch
			out.Pix[y*out.Stride+x] = uint8(edge*float64(len(pal)-1) + 0.5)
		}
	}
	return out
}

// placeImage returns the escape sequence that draws the image, as a halftone
// that fills the cell box, at the cursor without moving the cursor.
func placeImage(img image.Image, cols, rows int, cellW, cellH float64) (string, error) {
	pitch := max(3, int(cellW/4+0.5))
	dst := halftone(img, int(float64(cols)*cellW), int(float64(rows)*cellH), pitch)
	// Scaling the dots causes moire, so give a size in cells only when the
	// terminal did not report its real cell size.
	box := ""
	if cellW == defaultCellW && cellH == defaultCellH {
		box = fmt.Sprintf("c=%d,r=%d,", cols, rows)
	}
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
			fmt.Fprintf(&sb, "\x1b_Ga=T,f=100,i=%d,p=1,%sC=1,q=2,m=%d;", imageID, box, more)
		} else {
			fmt.Fprintf(&sb, "\x1b_Gm=%d,q=2;", more)
		}
		sb.WriteString(data[:n])
		sb.WriteString("\x1b\\")
		data = data[n:]
	}
	return sb.String(), nil
}
