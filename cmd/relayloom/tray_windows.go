package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
)

func trayIcon() []byte {
	const size, ss = 32, 4
	icon := image.NewRGBA(image.Rect(0, 0, size, size))
	s := float64(size)
	pad := s * 0.0625
	radius := s * 0.22
	bars := [3][4]float64{
		{s * 0.24, s * 0.27, s * 0.76, s * 0.37},
		{s * 0.24, s * 0.45, s * 0.66, s * 0.55},
		{s * 0.24, s * 0.63, s * 0.56, s * 0.73},
	}
	barR := s * 0.03
	for y := range size {
		for x := range size {
			var tileHits, barHits float64
			for sy := range ss {
				for sx := range ss {
					px := float64(x) + (float64(sx)+0.5)/float64(ss)
					py := float64(y) + (float64(sy)+0.5)/float64(ss)
					if inRoundedRect(px, py, pad, pad, s-pad, s-pad, radius) {
						tileHits++
						for _, b := range bars {
							if inRoundedRect(px, py, b[0], b[1], b[2], b[3], barR) {
								barHits++
								break
							}
						}
					}
				}
			}
			if tileHits == 0 {
				continue
			}
			alpha := tileHits / float64(ss*ss)
			barFrac := barHits / tileHits
			icon.SetRGBA(x, y, color.RGBA{
				R: uint8(math.Round(33*(1-barFrac) + 255*barFrac)),
				G: uint8(math.Round(111*(1-barFrac) + 255*barFrac)),
				B: uint8(math.Round(174*(1-barFrac) + 255*barFrac)),
				A: uint8(math.Round(alpha * 255)),
			})
		}
	}
	var data bytes.Buffer
	_ = png.Encode(&data, icon)
	return data.Bytes()
}

func inRoundedRect(px, py, x0, y0, x1, y1, r float64) bool {
	if px < x0 || px > x1 || py < y0 || py > y1 {
		return false
	}
	cx0, cy0, cx1, cy1 := x0+r, y0+r, x1-r, y1-r
	var dx, dy float64
	if px < cx0 {
		dx = cx0 - px
	} else if px > cx1 {
		dx = px - cx1
	}
	if py < cy0 {
		dy = cy0 - py
	} else if py > cy1 {
		dy = py - cy1
	}
	return dx*dx+dy*dy <= r*r
}
