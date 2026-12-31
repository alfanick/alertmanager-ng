// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package ng

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"
)

func encodeCapture(t *testing.T, img image.Image) []byte {
	t.Helper()
	var data bytes.Buffer
	require.NoError(t, png.Encode(&data, img))
	return data.Bytes()
}

// Draw the geometry of the plot, deliberately putting a vertical grid line
// on the three-quarter mark. The query editor may occupy many more rows.
func exploreCapture(t *testing.T, offset int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1040, 780+offset))
	fill := func(rect image.Rectangle, c color.Color) {
		draw.Draw(img, rect, image.NewUniform(c), image.Point{}, draw.Src)
	}
	grid := color.RGBA{232, 233, 234, 255}
	fill(img.Bounds(), color.White)
	fill(image.Rect(200, 21, 1010, 100+offset), grid)
	fill(image.Rect(212, 225, 654, 253+offset), color.Black)
	for y := 337; y <= 625; y += 36 {
		fill(image.Rect(220, y+offset, 1009, y+offset+1), grid)
	}
	for x := 240; x <= 1008; x += 60 {
		fill(image.Rect(x, 330+offset, x+1, 631+offset), grid)
	}
	fill(image.Rect(600, 270+offset, 601, 271+offset), grid)
	for y := 330; y <= 630; y++ {
		img.SetRGBA(218+y, y+offset, color.RGBA{22, 126, 16, 255})
	}
	return encodeCapture(t, img)
}

func TestChartPNG(t *testing.T) {
	t.Parallel()
	short, err := chartPNG(exploreCapture(t, 0))
	require.NoError(t, err)
	long, err := chartPNG(exploreCapture(t, 250))
	require.NoError(t, err)
	require.Equal(t, short, long)
	img, err := png.Decode(bytes.NewReader(short))
	require.NoError(t, err)
	require.Equal(t, image.Rect(0, 0, 789, 301), img.Bounds())
	require.Equal(t, color.RGBA{22, 126, 16, 255}, img.At(328, 0))
	for _, data := range [][]byte{
		[]byte("<html>sign in</html>"),
		long[:len(long)/2],
		encodeCapture(t, image.NewGray(image.Rect(0, 0, 2200, 300))),
		encodeCapture(t, image.NewGray(image.Rect(0, 0, 950, 620))),
		encodeCapture(t, image.NewNRGBA(image.Rect(0, 0, 10, 10))),
	} {
		result, err := chartPNG(data)
		require.Error(t, err)
		require.Empty(t, result)
	}
}
