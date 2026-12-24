package artwork

import (
	"bytes"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"

	"github.com/cockroachdb/errors"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	MIME = "image/jpeg"

	maxPixels = 100_000_000
	quality   = 90
)

// ! The sizes rekordbox writes to a device.
const (
	Medium = 240
	Small  = 80
)

// ! Fit returns the picture as a JPEG no larger than side in either direction. One that already is stays
// ! as it is, and none is enlarged.
func Fit(data []byte, side int) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errors.Wrap(err, "artwork")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxPixels/cfg.Height {
		return nil, errors.Newf("artwork: %d by %d pixels", cfg.Width, cfg.Height)
	}
	longest := max(cfg.Width, cfg.Height)
	if format == "jpeg" && longest <= side {
		return data, nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.Wrap(err, "artwork")
	}
	w, h := cfg.Width, cfg.Height
	if longest > side {
		w, h = max(w*side/longest, 1), max(h*side/longest, 1)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: quality}); err != nil {
		return nil, errors.Wrap(err, "artwork")
	}
	return out.Bytes(), nil
}
