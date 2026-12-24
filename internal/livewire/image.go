package livewire

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"cugachat/internal/store"
)

const (
	maxImageBytes  = 10 << 20
	maxImagePixels = 50_000_000
	imageWidth     = 960 // sharp enough at full width on a phone
	// Smaller ones are logos, icons and tracking pixels.
	minImageWidth, minImageHeight = 200, 100
)

// saveImage downloads a picture and saves a small copy, returning its file
// name. Re-encoding it keeps the folder small, drops any metadata, and means
// that browsers only ever get a plain JPEG made here.
func (s *Service) saveImage(ctx context.Context, rawURL string) (string, error) {
	resp, err := s.Fetcher.Get(ctx, rawURL, http.Header{"Accept": {"image/jpeg,image/png,image/webp,image/gif;q=0.8"}}, maxImageBytes)
	if err != nil {
		return "", err
	}
	data, err := shrinkImage(resp.Body)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(s.ImagesDir, 0o750); err != nil {
		return "", err
	}
	name := store.NewID() + ".jpg"
	return name, os.WriteFile(filepath.Join(s.ImagesDir, name), data, 0o640)
}

func shrinkImage(data []byte) ([]byte, error) {
	// Check the size first: a small file can unpack into a huge picture.
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width < minImageWidth || cfg.Height < minImageHeight {
		return nil, errors.New("image is too small")
	}
	if cfg.Width > maxImagePixels/cfg.Height {
		return nil, errors.New("image is too large")
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if w > imageWidth {
		w, h = imageWidth, max(1, h*imageWidth/w)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src) // JPEG has no transparency
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
