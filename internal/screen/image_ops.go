package screen

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strconv"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	xdraw "golang.org/x/image/draw"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

var somPalette = []color.RGBA{
	{R: 239, G: 68, B: 68, A: 255},  // Red
	{R: 37, G: 99, B: 235, A: 255},  // Blue
	{R: 22, G: 163, B: 74, A: 255},  // Green
	{R: 217, G: 119, B: 6, A: 255},  // Amber
	{R: 147, G: 51, B: 234, A: 255}, // Purple
	{R: 13, G: 148, B: 136, A: 255}, // Teal
}

// DownscaleImage resizes img proportionally so its width does not exceed maxWidth.
func DownscaleImage(img image.Image, maxWidth int) image.Image {
	if img == nil || maxWidth <= 0 {
		return img
	}
	bounds := img.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()
	if w <= maxWidth || w <= 0 || h <= 0 {
		return img
	}

	newH := (h * maxWidth) / w
	if newH < 1 {
		newH = 1
	}

	dst := image.NewRGBA(image.Rect(0, 0, maxWidth, newH))
	xdraw.BiLinear.Scale(dst, dst.Bounds(), img, bounds, xdraw.Over, nil)
	return dst
}

// DownscalePNG decodes PNG bytes, downscales to maxWidth if wider, and re-encodes as PNG.
func DownscalePNG(pngBytes []byte, maxWidth int) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, fmt.Errorf("screen: decode png: %w", err)
	}
	scaled := DownscaleImage(img, maxWidth)
	return EncodePNG(scaled)
}

// EncodePNG encodes an image into in-memory PNG bytes.
func EncodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("screen: encode png: %w", err)
	}
	return buf.Bytes(), nil
}

// HasChanged performs a perceptual diff between two PNG frames by comparing
// downsampled thumbnails. Falls back to byte equality if decoding fails.
func HasChanged(prev, curr []byte) bool {
	if len(prev) == 0 || len(curr) == 0 {
		return !bytes.Equal(prev, curr)
	}
	if bytes.Equal(prev, curr) {
		return false
	}

	prevThumb, err := decodeThumbnail(prev, constants.DefaultDiffThumbSize)
	if err != nil {
		return true
	}
	currThumb, err := decodeThumbnail(curr, constants.DefaultDiffThumbSize)
	if err != nil {
		return true
	}

	return thumbnailsDiffer(prevThumb, currThumb)
}

func decodeThumbnail(pngBytes []byte, size int) (*image.RGBA, error) {
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, err
	}
	thumb := image.NewRGBA(image.Rect(0, 0, size, size))
	xdraw.BiLinear.Scale(thumb, thumb.Bounds(), img, img.Bounds(), xdraw.Over, nil)
	return thumb, nil
}

func thumbnailsDiffer(a, b *image.RGBA) bool {
	bounds := a.Bounds()
	totalPixels := bounds.Dx() * bounds.Dy()
	if totalPixels == 0 {
		return false
	}

	changed := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if pixelDelta(a.RGBAAt(x, y), b.RGBAAt(x, y)) > constants.DefaultDiffPixelDelta {
				changed++
			}
		}
	}

	ratio := float64(changed) / float64(totalPixels)
	return ratio > constants.DefaultDiffThreshold
}

func pixelDelta(c1, c2 color.RGBA) int {
	dr := absInt(int(c1.R) - int(c2.R))
	dg := absInt(int(c1.G) - int(c2.G))
	db := absInt(int(c1.B) - int(c2.B))
	return (dr + dg + db) / 3
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// AnnotateSoM draws a lightweight coordinate grid and numbered bounding boxes
// onto an in-memory PNG for Set-of-Mark visual grounding.
func AnnotateSoM(pngBytes []byte, elements []Element) ([]byte, error) {
	src, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, fmt.Errorf("screen: decode png for SoM: %w", err)
	}

	bounds := src.Bounds()
	canvas := image.NewRGBA(bounds)
	draw.Draw(canvas, bounds, src, bounds.Min, draw.Src)

	drawCoordinateGrid(canvas, constants.DefaultSoMGridStep)
	for idx, el := range elements {
		if el.Width <= 0 || el.Height <= 0 {
			continue
		}
		boxColor := somPalette[idx%len(somPalette)]
		rect := image.Rect(el.X, el.Y, el.X+el.Width, el.Y+el.Height).Intersect(bounds)
		if rect.Empty() {
			continue
		}
		drawRectBorder(canvas, rect, 2, boxColor)
		drawBadge(canvas, rect.Min.X, rect.Min.Y, strconv.Itoa(idx+1), boxColor)
	}

	return EncodePNG(canvas)
}

func drawCoordinateGrid(canvas *image.RGBA, step int) {
	if step <= 0 {
		return
	}
	bounds := canvas.Bounds()
	gridColor := color.RGBA{R: 120, G: 120, B: 120, A: 80}

	for x := bounds.Min.X + step; x < bounds.Max.X; x += step {
		drawVerticalLine(canvas, x, bounds.Min.Y, bounds.Max.Y, gridColor)
	}
	for y := bounds.Min.Y + step; y < bounds.Max.Y; y += step {
		drawHorizontalLine(canvas, y, bounds.Min.X, bounds.Max.X, gridColor)
	}
}

func drawVerticalLine(canvas *image.RGBA, x, y0, y1 int, c color.Color) {
	for y := y0; y < y1; y++ {
		canvas.Set(x, y, blendPixel(canvas.RGBAAt(x, y), c))
	}
}

func drawHorizontalLine(canvas *image.RGBA, y, x0, x1 int, c color.Color) {
	for x := x0; x < x1; x++ {
		canvas.Set(x, y, blendPixel(canvas.RGBAAt(x, y), c))
	}
}

func blendPixel(dst color.RGBA, src color.Color) color.RGBA {
	sr, sg, sb, sa := src.RGBA()
	if sa == 0 {
		return dst
	}
	alpha := sa >> 8
	invAlpha := 255 - alpha
	r := ((uint32(dst.R) * invAlpha) + ((sr >> 8) * alpha)) / 255
	g := ((uint32(dst.G) * invAlpha) + ((sg >> 8) * alpha)) / 255
	b := ((uint32(dst.B) * invAlpha) + ((sb >> 8) * alpha)) / 255
	return color.RGBA{R: clampUint8(r), G: clampUint8(g), B: clampUint8(b), A: 255}
}

func clampUint8(v uint32) uint8 {
	if v > 255 {
		return 255
	}
	return uint8(v)
}

func drawRectBorder(canvas *image.RGBA, r image.Rectangle, thickness int, c color.RGBA) {
	bounds := canvas.Bounds()
	for t := 0; t < thickness; t++ {
		top := clampInt(r.Min.Y+t, bounds.Min.Y, bounds.Max.Y-1)
		bottom := clampInt(r.Max.Y-1-t, bounds.Min.Y, bounds.Max.Y-1)
		left := clampInt(r.Min.X+t, bounds.Min.X, bounds.Max.X-1)
		right := clampInt(r.Max.X-1-t, bounds.Min.X, bounds.Max.X-1)

		for x := left; x <= right; x++ {
			canvas.SetRGBA(x, top, c)
			canvas.SetRGBA(x, bottom, c)
		}
		for y := top; y <= bottom; y++ {
			canvas.SetRGBA(left, y, c)
			canvas.SetRGBA(right, y, c)
		}
	}
}

func drawBadge(canvas *image.RGBA, x, y int, label string, bg color.RGBA) {
	face := basicfont.Face7x13
	textW := len(label) * 7
	padX := 3
	padY := 2
	badgeW := textW + padX*2
	badgeH := 13 + padY*2

	bounds := canvas.Bounds()
	bx := clampInt(x, bounds.Min.X, maxInt(bounds.Min.X, bounds.Max.X-badgeW))
	by := clampInt(y-badgeH, bounds.Min.Y, maxInt(bounds.Min.Y, bounds.Max.Y-badgeH))

	badgeRect := image.Rect(bx, by, bx+badgeW, by+badgeH).Intersect(bounds)
	draw.Draw(canvas, badgeRect, &image.Uniform{C: bg}, image.Point{}, draw.Src)

	d := &font.Drawer{
		Dst:  canvas,
		Src:  image.NewUniform(color.White),
		Face: face,
		Dot:  fixed.P(bx+padX, by+padY+11),
	}
	d.DrawString(label)
}

func clampInt(v, minVal, maxVal int) int {
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
