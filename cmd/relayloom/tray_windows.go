package main

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
)

func trayIcon() []byte {
	icon := image.NewRGBA(image.Rect(0, 0, 32, 32))
	blue := image.NewUniform(color.RGBA{R: 33, G: 111, B: 174, A: 255})
	draw.Draw(icon, image.Rect(2, 2, 30, 30), blue, image.Point{}, draw.Src)
	white := image.NewUniform(color.White)
	for _, line := range []image.Rectangle{image.Rect(8, 9, 24, 12), image.Rect(8, 15, 21, 18), image.Rect(8, 21, 18, 24)} {
		draw.Draw(icon, line, white, image.Point{}, draw.Src)
	}
	var data bytes.Buffer
	_ = png.Encode(&data, icon)
	return data.Bytes()
}
