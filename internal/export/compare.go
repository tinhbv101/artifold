package export

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"

	"teampages/internal/pages"
	"teampages/internal/thumbs"
)

const compareGap = 16

// CompareVersions renders versions a and b of a plain page, each loaded from sign(version), under the caller's export
// slot and returns them side by side as one PNG.
func (s *Service) CompareVersions(ctx context.Context, userID int64, pageID string, a, b int, sign func(version int) string) (Result, error) {
	if s.c == nil {
		return Result{}, ErrOff
	}
	p, err := s.d.Access(ctx, userID, pageID)
	if err != nil {
		return Result{}, err
	}
	if p.LiveKind != "" {
		return Result{}, ErrUnsupported
	}
	for _, v := range []int{a, b} {
		if v < 1 || v > p.CurrentVersion {
			return Result{}, pages.ErrNotFound
		}
	}
	release, err := s.acquire(ctx, userID)
	if err != nil {
		return Result{}, err
	}
	defer release()
	shot := thumbs.Shot{W: 1280, H: 800, Scale: 1, Timeout: timeout, MaxBytes: pngMax}
	var imgs [2]image.Image
	for i, v := range []int{a, b} {
		data, err := s.render(ctx, sign(v), job{shot: shot})
		if err == nil {
			imgs[i], err = png.Decode(bytes.NewReader(data))
		}
		if s.onResult != nil && ctx.Err() == nil {
			s.onResult(err)
		}
		if err != nil {
			return Result{}, fmt.Errorf("export: compare: %w", err)
		}
	}
	data, err := sideBySide(imgs[0], imgs[1])
	if err != nil {
		return Result{}, err
	}
	return Result{Data: data, MIME: "image/png", Filename: fmt.Sprintf("%s v%d-v%d", p.Title, a, b)}, nil
}

func sideBySide(l, r image.Image) ([]byte, error) {
	lb, rb := l.Bounds(), r.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, lb.Dx()+compareGap+rb.Dx(), max(lb.Dy(), rb.Dy())))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.RGBA{0xe5, 0xe5, 0xe5, 0xff}), image.Point{}, draw.Src)
	draw.Draw(dst, image.Rect(0, 0, lb.Dx(), lb.Dy()), l, lb.Min, draw.Src)
	draw.Draw(dst, image.Rect(lb.Dx()+compareGap, 0, dst.Bounds().Dx(), rb.Dy()), r, rb.Min, draw.Src)
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return nil, fmt.Errorf("export: compare: %w", err)
	}
	return out.Bytes(), nil
}
