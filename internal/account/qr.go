package account

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"strings"
)

// Sample the original provider image on its module grid; rescaling to an
// arbitrary terminal width would merge modules and break phone scanning.
func drawQR(w io.Writer, b []byte) error {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width > 2048 || cfg.Height > 2048 {
		return errors.New("无效的登录二维码图片")
	}
	im, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return err
	}
	dark := func(x, y int) bool {
		r, g, bl, a := im.At(x, y).RGBA()
		return a > 32768 && r+g+bl < 3*32768
	}
	bounds := im.Bounds()
	x0, y0, x1, y1 := bounds.Max.X, bounds.Max.Y, 0, 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if dark(x, y) {
				x0 = min(x0, x)
				y0 = min(y0, y)
				x1 = max(x1, x+1)
				y1 = max(y1, y+1)
			}
		}
	}
	if x0 >= x1 || y0 >= y1 {
		return errors.New("登录二维码为空")
	}
	x := x0
	for x < x1 && dark(x, y0) {
		x++
	}
	// The top edge of a QR finder pattern spans seven modules.
	if x == x0 {
		return errors.New("不能定位二维码标记")
	}
	n := 21 + 4*int(math.Round((7*float64(x1-x0)/float64(x-x0)-21)/4))
	if n < 21 || n > 177 {
		return errors.New("无法识别二维码的网格尺寸")
	}
	cell := func(col, row int) bool {
		return row >= 0 && col >= 0 && row < n && col < n && dark(x0+(2*col+1)*(x1-x0)/(2*n), y0+(2*row+1)*(y1-y0)/(2*n))
	}
	var out strings.Builder
	for y := -4; y < n+4; y += 2 {
		out.WriteString("\033[30;107m")
		for x := -4; x < n+4; x++ {
			upper, lower := cell(x, y), cell(x, y+1)
			switch {
			case upper && lower:
				out.WriteRune('█')
			case upper:
				out.WriteRune('▀')
			case lower:
				out.WriteRune('▄')
			default:
				out.WriteByte(' ')
			}
		}
		out.WriteString("\033[0m\n")
	}
	_, err = fmt.Fprint(w, out.String())
	return err
}
