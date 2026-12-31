// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package ng

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"slices"
)

// Explore lays out the editor above the plot. A fixed pixel offset would
// show query text for long expressions. Locate the rectangular time-series
// grid and fail closed for empty panels, login prompts and unknown layouts.
// Only the chart is returned to the browser or retained in the cache.
func chartPNG(data []byte) ([]byte, error) {
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 500 || config.Height < 300 || config.Width > 2048 || config.Height > 2048 {
		return nil, errors.New("invalid Grafana PNG dimensions")
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("read Grafana PNG: %w", err)
	}
	pixels, ok := src.(*image.RGBA)
	if !ok {
		pixels = image.NewRGBA(src.Bounds())
		draw.Draw(pixels, pixels.Bounds(), src, image.Point{}, draw.Src)
	}
	area, ok := plotBounds(pixels)
	if !ok {
		return nil, errors.New("no Grafana time-series grid")
	}
	var out bytes.Buffer
	if err := png.Encode(&out, pixels.SubImage(area)); err != nil {
		return nil, fmt.Errorf("encode Grafana chart: %w", err)
	}
	return out.Bytes(), nil
}

// In Grafana's light theme long, thin grid lines share a neutral grey.
// Find the dominant horizontal grid colour, then intersect those rows with
// the vertical grid. The thresholds are relative to the rendered viewport.
func plotBounds(img *image.RGBA) (image.Rectangle, bool) {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	type line struct{ y, left, right int }
	rows := map[uint32][]line{}
	var grid []line
	var shade uint32
	pixel := func(x, y int) uint32 {
		i := y*img.Stride + x*4
		p := img.Pix[i : i+3]
		return uint32(p[0])<<16 | uint32(p[1])<<8 | uint32(p[2])
	}
	for y := 1; y < h-1; y++ {
		// A grid line occupies more than half the viewport. Find the
		// majority colour without assuming where the vertical lines fall.
		var key uint32
		votes := 0
		for x := range w {
			v := pixel(x, y)
			if votes == 0 {
				key = v
			}
			if v == key {
				votes++
			} else {
				votes--
			}
		}
		r, g, b := int(key>>16), int(key>>8&255), int(key&255)
		if r < 210 || r > 245 || max(r, g, b)-min(r, g, b) > 6 {
			continue
		}
		count, left, right := 0, w, 0
		for x := range w {
			if pixel(x, y) == key && pixel(x, y-1) != key && pixel(x, y+1) != key {
				count++
				left = min(left, x)
				right = x
			}
		}
		if count > w/2 {
			rows[key] = append(rows[key], line{y, left, right})
			if len(rows[key]) > len(grid) {
				grid, shade = rows[key], key
			}
		}
	}
	if len(grid) < 3 {
		return image.Rectangle{}, false
	}
	top, bottom := grid[0].y, grid[len(grid)-1].y
	if bottom-top < 80 {
		return image.Rectangle{}, false
	}
	left, right := 0, w-1
	for _, row := range grid {
		left = max(left, row.left)
		right = min(right, row.right)
	}
	// A trace or vertical line can interrupt a horizontal rule at its edge.
	if right-left < w/2 {
		return image.Rectangle{}, false
	}
	var tops, bottoms []int
	for x := left; x <= right; x++ {
		n, first, last := 0, h, 0
		for y := max(top-90, 0); y <= min(bottom+90, h-1); y++ {
			if pixel(x, y) == shade {
				n++
				first = min(first, y)
				last = y
			}
		}
		if n > (bottom-top)/2 {
			tops = append(tops, first)
			bottoms = append(bottoms, last)
		}
	}
	if len(tops) < 2 {
		return image.Rectangle{}, false
	}
	// Stray pixels of the same colour in labels or controls must not
	// change the crop. Most vertical lines end exactly at the plot edge.
	slices.Sort(tops)
	slices.Sort(bottoms)
	return image.Rect(left, tops[len(tops)/2], right+1, bottoms[len(bottoms)/2]+1), true
}
