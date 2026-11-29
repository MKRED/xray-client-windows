//go:build windows

package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
)

// trayIcon рисует значок 32×32: кольцо с чертой «питания»,
// зелёное при подключении и серое без него.
func trayIcon(on bool) []byte {
	const n = 32
	fg := color.NRGBA{0x9A, 0xA1, 0xAD, 0xFF}
	bg := color.NRGBA{0x1C, 0x1F, 0x26, 0xFF}
	if on {
		fg = color.NRGBA{0x3D, 0xDC, 0x84, 0xFF}
		bg = color.NRGBA{0x1C, 0x2A, 0x22, 0xFF}
	}
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	c := float64(n-1) / 2
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			dx, dy := float64(x)-c, float64(y)-c
			r := math.Hypot(dx, dy)
			switch {
			case r <= 15.5:
				img.SetNRGBA(x, y, bg)
			default:
				continue
			}
			ang := math.Atan2(dx, -dy) * 180 / math.Pi // 0 — вверх
			ring := r >= 7.5 && r <= 10.5 && math.Abs(ang) > 35
			bar := math.Abs(dx) <= 1.5 && dy >= -12 && dy <= -2
			if ring || bar {
				img.SetNRGBA(x, y, fg)
			}
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}
