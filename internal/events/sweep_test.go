package events

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// putImage writes a file called name into the app's image directory, last modified at mod.
func putImage(t *testing.T, ts *testSite, name string, mod time.Time) string {
	t.Helper()
	dir := ts.app.imageDir()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("image"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
	return p
}

func exists(t *testing.T, p string) bool {
	t.Helper()
	_, err := os.Stat(p)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

func TestSweepImages(t *testing.T) {
	ts := newTestSite(t)
	ctx := context.Background()
	old, recent := ts.clock.Add(-25*time.Hour), ts.clock.Add(-23*time.Hour)

	unusedOld := putImage(t, ts, "0123456789abcdef0123456789abcdef.jpg", old)
	unusedNew := putImage(t, ts, "11111111111111111111111111111111.png", recent)
	cancelledImg := "22222222222222222222222222222222.jpg"
	usedByCancelled := putImage(t, ts, cancelledImg, old)
	pastImg := "33333333333333333333333333333333.png"
	usedByPast := putImage(t, ts, pastImg, old)
	other := putImage(t, ts, "notes.txt", old)
	temp := putImage(t, ts, ".upload-123456", old)

	d := bowling(ts, ts.hosts.Chris)
	d.Image = cancelledImg
	id := ts.create(d)
	if err := ts.repo.Cancel(ctx, id, testNow); err != nil {
		t.Fatal(err)
	}
	p := draft("Skating", testNow.Add(-30*24*time.Hour), ts.hosts.Grace)
	p.Image = pastImg
	ts.create(p)

	n, err := ts.app.sweepImages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("removed %d, want 1", n)
	}
	if exists(t, unusedOld) {
		t.Error("an unused image older than a day survived")
	}
	for _, p := range []string{unusedNew, usedByCancelled, usedByPast, other, temp} {
		if !exists(t, p) {
			t.Errorf("%s was removed", filepath.Base(p))
		}
	}
}

func TestSweepImagesWithoutDirectory(t *testing.T) {
	ts := newTestSite(t)
	if n, err := ts.app.sweepImages(context.Background()); err != nil || n != 0 {
		t.Fatalf("sweep without an image directory: %d, %v", n, err)
	}
}

func TestRunSweepsHourly(t *testing.T) {
	ts := newTestSite(t)
	ctx := context.Background()
	start := ts.clock
	tickAt := func(after time.Duration) {
		t.Helper()
		ts.clock = start.Add(after)
		ts.app.background(ctx)
	}
	oldImage := func(name string) string {
		return putImage(t, ts, name, ts.clock.Add(-48*time.Hour))
	}

	first := oldImage("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.jpg")
	tickAt(0)
	if exists(t, first) {
		t.Fatal("the first tick didn't sweep")
	}
	second := oldImage("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.jpg")
	for _, m := range []time.Duration{time.Minute, 30 * time.Minute, 59 * time.Minute} {
		tickAt(m)
		if !exists(t, second) {
			t.Fatalf("swept again %v after the last sweep", m)
		}
	}
	tickAt(time.Hour)
	if exists(t, second) {
		t.Fatal("no sweep an hour after the last")
	}
	third := oldImage("cccccccccccccccccccccccccccccccc.jpg")
	tickAt(time.Hour + 59*time.Minute)
	if !exists(t, third) {
		t.Fatal("swept again within the hour")
	}
	tickAt(2 * time.Hour)
	if exists(t, third) {
		t.Fatal("no sweep two hours in")
	}
}
