// Package screen isolates platform capture from image editing and MyGo UI.
package screen

import (
	"context"
	"image"
)

type Target struct {
	ID     int64
	Bounds image.Rectangle // MyGo's display coordinates (DIPs).
}

func Capture(ctx context.Context, target Target) (image.Image, error) { return capture(ctx, target) }
