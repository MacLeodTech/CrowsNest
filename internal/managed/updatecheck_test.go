package managed

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeResolver struct {
	mu  sync.Mutex
	to  map[string]string
	err error
	n   int
}

func (f *fakeResolver) Digest(_ context.Context, ref string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	return f.to[ref], f.err
}

func TestCheckUpdatesFlagsANewerBuildWithoutTouchingTheGame(t *testing.T) {
	m, fd := newManager(t)
	if err := m.Enable(mcReq); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "minecraft", StateReady)
	d1, d2 := defaultDigest(mcRef), "sha256:"+strings.Repeat("2", 64)
	r := &fakeResolver{to: map[string]string{mcRef: d1}}
	m.Resolver = r

	if err := m.CheckUpdates(context.Background()); err != nil {
		t.Fatal(err)
	}
	if in := info(t, m, "minecraft"); in.UpdateAvailable || in.UpdateCheckedAt == "" {
		t.Errorf("same digest: %+v", in)
	}

	r.to[mcRef] = d2
	if err := m.CheckUpdates(context.Background()); err != nil {
		t.Fatal(err)
	}
	in := info(t, m, "minecraft")
	if !in.UpdateAvailable || in.LatestDigest != d2 || in.Digest != d1 {
		t.Errorf("newer build: %+v", in)
	}
	if _, n := fd.lastCreate(); n != 1 || len(fd.removed) != 0 || len(fd.pulled) != 1 {
		t.Errorf("the check changed something: creates %d removed %v pulled %v", n, fd.removed, fd.pulled)
	}

	// Update image to that build clears the flag
	fd.point(mcRef, d2)
	if err := m.Refresh("minecraft"); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "minecraft", StateReady)
	if in := info(t, m, "minecraft"); in.UpdateAvailable {
		t.Errorf("still flagged after updating: %+v", in)
	}
}

func TestCheckUpdatesFailureKeepsWhatWasKnown(t *testing.T) {
	m, _ := newManager(t)
	if err := m.Enable(mcReq); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "minecraft", StateReady)
	d2 := "sha256:" + strings.Repeat("2", 64)
	r := &fakeResolver{to: map[string]string{mcRef: d2}}
	m.Resolver = r
	_ = m.CheckUpdates(context.Background())
	r.err = errors.New("registry down")
	if err := m.CheckUpdates(context.Background()); err == nil {
		t.Error("error swallowed")
	}
	if in := info(t, m, "minecraft"); !in.UpdateAvailable {
		t.Errorf("a failed look-up cleared the flag: %+v", in)
	}
}

func TestCheckUpdatesOffWithoutAResolver(t *testing.T) {
	m, _ := newManager(t)
	if err := m.CheckUpdates(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestUntilNext(t *testing.T) {
	loc := time.UTC
	at := func(h, m int) time.Time { return time.Date(2026, 12, 9, h, m, 0, 0, loc) }
	if d := untilNext(at(1, 0), 3, 0); d != 2*time.Hour {
		t.Errorf("before: %v", d)
	}
	if d := untilNext(at(3, 0), 3, 0); d != 24*time.Hour {
		t.Errorf("at the minute: %v", d)
	}
	if d := untilNext(at(4, 30), 3, 0); d != 22*time.Hour+30*time.Minute {
		t.Errorf("after: %v", d)
	}
}
