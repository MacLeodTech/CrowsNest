package managed

import (
	"context"
	"log"
	"time"

	"github.com/macleodtech/crowsnest/internal/logging"
)

// TagResolver says which digest a repo:tag points to in its registry right now (internal/imagecheck).
type TagResolver interface {
	Digest(ctx context.Context, ref string) (string, error)
}

// updateSeen is what the last registry look-up found for a game's image.
type updateSeen struct {
	digest string
	at     time.Time
}

// CheckUpdates asks the registry, for each game that runs a pinned image, which digest its tag points to now and
// remembers it. Nothing is pulled and nothing running is touched; Info then says whether a newer build exists.
// A game whose look-up fails keeps what it had. The first error is returned, after all games were tried.
func (m *Manager) CheckUpdates(ctx context.Context) error {
	if m.Resolver == nil {
		return nil
	}
	type job struct{ id, ref string }
	m.mu.Lock()
	var jobs []job
	for _, e := range m.entries {
		if e.Digest != "" && e.Image != "" {
			jobs = append(jobs, job{e.ID, e.Image})
		}
	}
	m.mu.Unlock()
	var first error
	for _, j := range jobs {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		d, err := m.Resolver.Digest(cctx, j.ref)
		cancel()
		if err != nil {
			log.Printf("managed: update check for %s failed: %s", logging.Clean(j.id), logging.Clean(err.Error()))
			if first == nil {
				first = err
			}
			continue
		}
		m.mu.Lock()
		if e := m.find(j.id); e != nil && e.Image == j.ref {
			e.seen = updateSeen{digest: d, at: time.Now()}
		}
		m.mu.Unlock()
	}
	return first
}

// RunUpdateChecks checks once soon after start (the result is kept in memory only) and then every day at the
// given local time ("03:00"), until ctx ends.
func (m *Manager) RunUpdateChecks(ctx context.Context, at string) {
	hh, mm := 3, 0
	if t, err := time.Parse("15:04", at); err == nil {
		hh, mm = t.Hour(), t.Minute()
	}
	wait := time.Minute
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		_ = m.CheckUpdates(ctx)
		wait = untilNext(time.Now(), hh, mm)
	}
}

// untilNext is how long from now until the next hh:mm local time.
func untilNext(now time.Time, hh, mm int) time.Duration {
	next := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next.Sub(now)
}

// newerDigest is the registry's digest when it differs from the one the game runs, else "".
func newerDigest(e *entry) string {
	if e.Digest == "" || e.seen.digest == "" || e.seen.digest == e.Digest {
		return ""
	}
	return e.seen.digest
}

// UpdatesAvailable lists the games whose registry tag points to a newer image than the one they run.
func (m *Manager) UpdatesAvailable() map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]bool{}
	for _, e := range m.entries {
		if newerDigest(e) != "" {
			out[e.ID] = true
		}
	}
	return out
}
