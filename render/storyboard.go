package render

import (
	"image"
	"image/color"

	"golang.org/x/image/draw"
)

// A storyboard is a flow's key frames on one sheet, in order: the whole
// walk-through at a glance, for a README or a written report. Each cell is
// a key frame scaled down, never redrawn, so it shows what the video
// shows; the band at the top of every frame says which stage it is.

const (
	boardCellW  = 1200 // the widest a frame is shown
	boardGap    = 28
	boardMargin = 32
)

// Storyboard lays keys out in a grid on bg. It returns nil for no frames.
func Storyboard(keys []Keyframe, bg, edge color.NRGBA) *image.NRGBA {
	var frames []*image.NRGBA
	for _, k := range keys {
		if k.Image != nil {
			frames = append(frames, k.Image)
		}
	}
	n := len(frames)
	if n == 0 {
		return nil
	}
	cols := 2
	switch {
	case n <= 2:
		cols = 1
	case n > 8:
		cols = 3
	}
	fw, fh := frames[0].Rect.Dx(), frames[0].Rect.Dy()
	cw := min(fw, boardCellW)
	ch := fh * cw / fw
	rows := (n + cols - 1) / cols
	out := image.NewNRGBA(image.Rect(0, 0, 2*boardMargin+cols*cw+(cols-1)*boardGap, 2*boardMargin+rows*ch+(rows-1)*boardGap))
	fillRect(out, out.Rect, bg)
	for i, f := range frames {
		x := boardMargin + (i%cols)*(cw+boardGap)
		y := boardMargin + (i/cols)*(ch+boardGap)
		// A last row with fewer frames sits in the middle.
		if last := n - (rows-1)*cols; i/cols == rows-1 && last < cols {
			x += (cols - last) * (cw + boardGap) / 2
		}
		cell := image.Rect(x, y, x+cw, y+ch)
		fillRect(out, cell.Inset(-1), edge)
		if cw == fw {
			draw.Draw(out, cell, f, f.Rect.Min, draw.Src)
		} else {
			draw.CatmullRom.Scale(out, cell, f, f.Rect, draw.Src, nil)
		}
	}
	return out
}
