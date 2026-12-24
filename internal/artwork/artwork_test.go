package artwork_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/image/bmp"

	"github.com/DEADBA5E/CDB/internal/artwork"
)

func picture(t *testing.T, w, h int, asPNG bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	if !asPNG {
		for i := range img.Pix {
			img.Pix[i] = 0xff
		}
	}
	var b bytes.Buffer
	if asPNG {
		require.NoError(t, png.Encode(&b, img))
	} else {
		require.NoError(t, jpeg.Encode(&b, img, nil))
	}
	return b.Bytes()
}

func TestFit(t *testing.T) {
	t.Run("size", func(t *testing.T) {
		for _, tc := range []struct {
			h, w         int
			name         string
			png          bool
			wantH, wantW int
		}{
			{h: 1280, name: "large", w: 1280, wantH: 240, wantW: 240},
			{h: 300, name: "wide", w: 600, wantH: 120, wantW: 240},
			{h: 1000, name: "sliver", w: 1, wantH: 240, wantW: 1},
			{h: 100, name: "small png", png: true, w: 100, wantH: 100, wantW: 100},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b, err := artwork.Fit(picture(t, tc.w, tc.h, tc.png), artwork.Medium)
				require.NoError(t, err)
				cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
				require.NoError(t, err)
				require.Equal(t, "jpeg", format)
				require.Equal(t, []int{tc.wantW, tc.wantH}, []int{cfg.Width, cfg.Height})
			})
		}
	})
	t.Run("small jpeg", func(t *testing.T) {
		in := picture(t, 240, 240, false)
		out, err := artwork.Fit(in, artwork.Medium)
		require.NoError(t, err)
		require.Equal(t, in, out)
	})
	t.Run("transparent", func(t *testing.T) {
		b, err := artwork.Fit(picture(t, 10, 10, true), artwork.Medium)
		require.NoError(t, err)
		img, err := jpeg.Decode(bytes.NewReader(b))
		require.NoError(t, err)
		require.Equal(t, color.Gray{Y: 0xff}, color.GrayModel.Convert(img.At(5, 5)))
	})
	t.Run("formats", func(t *testing.T) {
		img := image.NewPaletted(image.Rect(0, 0, 300, 300), color.Palette{color.White})
		var bitmap, animation bytes.Buffer
		require.NoError(t, bmp.Encode(&bitmap, img))
		require.NoError(t, gif.Encode(&animation, img, nil))
		webp, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
		require.NoError(t, err)
		for _, tc := range []struct {
			data []byte
			name string
		}{{data: bitmap.Bytes(), name: "bmp"}, {data: animation.Bytes(), name: "gif"}, {data: webp, name: "webp"}} {
			t.Run(tc.name, func(t *testing.T) {
				b, err := artwork.Fit(tc.data, artwork.Medium)
				require.NoError(t, err)
				cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
				require.NoError(t, err)
				require.LessOrEqual(t, cfg.Width, artwork.Medium)
			})
		}
	})
	t.Run("not a picture", func(t *testing.T) {
		_, err := artwork.Fit([]byte("cover"), artwork.Medium)
		require.Error(t, err)
	})
	t.Run("too many pixels", func(t *testing.T) {
		b := picture(t, 1, 1, true)
		binary.BigEndian.PutUint32(b[16:], 1<<30)
		binary.BigEndian.PutUint32(b[20:], 1<<30)
		_, err := artwork.Fit(b, artwork.Medium)
		require.Error(t, err)
	})
}
