package events

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	// imageGrace is how long an image no event uses is kept: long enough for a host to finish
	// the form they previewed it in.
	imageGrace = 24 * time.Hour
	// sweepEvery is how often Run looks for images no event uses.
	sweepEvery = time.Hour
)

// background is one tick of Run: it sends the reminders due and, at most once every sweepEvery,
// sweeps away images no event uses.
func (a *App) background(ctx context.Context) {
	if err := a.remind(ctx); err != nil && ctx.Err() == nil {
		a.logger.ErrorContext(ctx, "sending reminders", "err", err)
	}
	now := a.now()
	if !a.swept.IsZero() && now.Sub(a.swept) < sweepEvery {
		return
	}
	a.swept = now
	n, err := a.sweepImages(ctx)
	if err != nil && ctx.Err() == nil {
		a.logger.ErrorContext(ctx, "sweeping images", "err", err)
	}
	if n > 0 {
		a.logger.InfoContext(ctx, "swept images no event uses", "removed", n)
	}
}

// sweepImages deletes the stored images that no event uses, cancelled and past ones included,
// and that were last modified more than imageGrace ago: previews of forms that were never saved.
// It leaves alone anything whose name isn't an image's, such as saveImage's temporary files, and
// returns how many it removed.
func (a *App) sweepImages(ctx context.Context) (int, error) {
	entries, err := os.ReadDir(a.imageDir())
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("events: sweep images: %w", err)
	}
	cutoff := a.now().Add(-imageGrace)
	removed := 0
	var errs []error
	for _, e := range entries {
		if ctx.Err() != nil {
			return removed, ctx.Err()
		}
		name := e.Name()
		if !e.Type().IsRegular() || !imageName.MatchString(name) {
			continue
		}
		info, err := e.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !info.ModTime().Before(cutoff) {
			continue
		}
		used, err := a.repo.ImageInUse(ctx, name)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		if used {
			continue
		}
		if err := os.Remove(filepath.Join(a.imageDir(), name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		removed++
	}
	return removed, errors.Join(errs...)
}
