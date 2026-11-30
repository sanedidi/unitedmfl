package aisvc

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"log/slog"
	"strings"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
)

// League kit (Liga formasi): one approved master serves every team that has no
// kit of its own, the team crest is put onto it by code. To get there the
// crest of the sample team is removed once: the model repaints only a small
// square around the crest, everything outside that square is copied from the
// sample pixel for pixel, so the sponsors cannot change.

// EraseInput: the master (PNG) and the crest box in its pixels.
type EraseInput struct {
	Image AssetIn `json:"image"`
	Box   Zone    `json:"box"`
}

// EraseResult is the master without the crest (PNG, the same size).
type EraseResult struct {
	Image    *Output `json:"image"`
	Provider string  `json:"provider"`
	Model    string  `json:"model"`
	Usage    Usage   `json:"usage"`
	MS       int64   `json:"ms"`
}

const erasePrompt = `Image 1 is a studio picture of a football jersey. The transparent area of the mask covers the team crest badge printed on the chest.
Remove that badge completely. Fill its place with the jersey's own fabric print: continue the surrounding shapes, halftone dots, lines and colours seamlessly, as if no badge had ever been printed there.
Do not draw any logo, letter, emblem, patch or new object. Keep the fabric folds and the lighting of the surrounding jersey. Change nothing outside the mask.`

// eraseMinSide: the square sent to the model is at least 1024 px — the image
// models refuse small sizes («below the current minimum pixel budget» for 512×512).
const eraseMinSide = 1024

// eraseGeometry returns the editable box (the crest plus a margin) and the
// square around it that is sent to the model.
func eraseGeometry(b image.Rectangle, box Zone) (edit image.Rectangle, paint Zone, err error) {
	r := box.rect()
	if box.W < 16 || box.H < 16 || !r.In(b) {
		return image.Rectangle{}, Zone{}, httpx.BadRequest("gerb ramkasi rasm ichida bo‘lishi kerak")
	}
	m := max(box.W, box.H) * 12 / 100
	edit = image.Rect(r.Min.X-m, r.Min.Y-m, r.Max.X+m, r.Max.Y+m).Intersect(b)
	side := max(edit.Dx(), edit.Dy()) * 3
	side = min(max(side, eraseMinSide), b.Dx(), b.Dy())
	side = side / 16 * 16
	cx, cy := (edit.Min.X+edit.Max.X)/2, (edit.Min.Y+edit.Max.Y)/2
	x := min(max(cx-side/2, b.Min.X), b.Max.X-side)
	y := min(max(cy-side/2, b.Min.Y), b.Max.Y-side)
	return edit, Zone{X: x, Y: y, W: side, H: side}, nil
}

// eraseAlpha marks the editable box, with a soft 6 px rim so the repaint blends in.
func eraseAlpha(b image.Rectangle, edit image.Rectangle) *image.Gray {
	a := image.NewGray(b)
	const rim = 6
	for y := edit.Min.Y; y < edit.Max.Y; y++ {
		for x := edit.Min.X; x < edit.Max.X; x++ {
			d := min(x-edit.Min.X, edit.Max.X-1-x, y-edit.Min.Y, edit.Max.Y-1-y)
			v := 255
			if d < rim {
				v = 128 + 127*d/rim // ≥128: still sent as editable, blended softly on the way back
			}
			a.SetGray(x, y, color.Gray{Y: uint8(v)})
		}
	}
	return a
}

// Erase removes the crest inside in.Box from the master.
func (s *Service) Erase(ctx context.Context, in EraseInput) (EraseResult, error) {
	if len(in.Image.Data) == 0 {
		return EraseResult{}, httpx.Validation(map[string]any{"image": "Etalon rasmi kerak"})
	}
	plate, err := decodeRGBA(in.Image.Data)
	if err != nil {
		return EraseResult{}, httpx.BadRequest("Etalon: " + err.Error())
	}
	edit, paint, err := eraseGeometry(plate.Bounds(), in.Box)
	if err != nil {
		return EraseResult{}, err
	}
	alpha := eraseAlpha(plate.Bounds(), edit)
	st, err := s.st.settings(ctx)
	if err != nil {
		return EraseResult{}, err
	}
	order, err := s.order(ctx, st)
	if err != nil {
		return EraseResult{}, err
	}
	start := time.Now()
	ctx, used := withUsage(ctx)
	var lastErr error
	for _, name := range order {
		c, _, err := s.st.credentials(ctx, name)
		if err != nil {
			return EraseResult{}, err
		}
		model := st.ImageModel[name]
		w, h := paint.W, paint.H
		if w < eraseMinSide { // a small picture: the crop is sent enlarged, the models refuse small sizes
			w, h = eraseMinSide, eraseMinSide
		}
		if name != "openai" || strings.HasPrefix(model, "gpt-image-1") || strings.HasPrefix(model, "chatgpt-image") {
			w, h = 1024, 1024
		}
		tmpl := cropRGBA(plate, paint.rect())
		if w != paint.W || h != paint.H {
			tmpl = stretch(tmpl, w, h)
		}
		job := ImageJob{Model: model, Prompt: erasePrompt, W: w, H: h, N: 1, Quality: st.Kit.EtalonQuality, Background: "opaque",
			Moderation: st.Moderation, People: st.People, Mask: maskRect(alpha, paint, w, h),
			Refs: []Ref{{Label: "jersey", Mime: "image/png", Data: encodePNG(tmpl)}}}
		raw, err := s.provs[name].Images(ctx, c, job)
		if err == nil {
			var gen *image.RGBA
			if gen, err = decodeRGBA(raw[0]); err == nil {
				final := composite(plate, alpha, paint, gen, false)
				return EraseResult{Image: &Output{Mime: "image/png", Data: encodePNG(final), Width: final.Bounds().Dx(), Height: final.Bounds().Dy()},
					Provider: name, Model: model, Usage: used(), MS: time.Since(start).Milliseconds()}, nil
			}
			err = fmt.Errorf("model javobi: %w", err)
		}
		lastErr = err
		slog.Warn("kit erase failed", "provider", name, "err", err)
		if ctx.Err() != nil {
			break
		}
	}
	return EraseResult{}, lastErr
}
