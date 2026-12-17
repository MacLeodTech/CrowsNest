package history

import (
	"path/filepath"
	"testing"
	"time"
)

// A hidden player drops out of the dashboard's views (time aboard, play stats, the join and leave lines) but
// stays in the log itself, so the audit record is whole and the player can be shown again.
func TestHiddenPlayersLeaveTheViewsNotTheLog(t *testing.T) {
	s, clock, _ := newStore(t, 0)
	hidden := filepath.Join(t.TempDir(), "hidden.json")
	if err := s.LoadHidden(hidden); err != nil {
		t.Fatal(err)
	}
	*clock = time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	s.Record(KindJoin, "g", "76561198036869882", "")
	s.Record(KindJoin, "g", "ann", "")
	*clock = clock.Add(2 * time.Hour)
	s.Record(KindLeave, "g", "76561198036869882", "")
	s.Record(KindLeave, "g", "ann", "")

	if err := s.HidePlayer("76561198036869882"); err != nil {
		t.Fatal(err)
	}
	if pt := s.Playtime(); len(pt) != 1 || pt[0].Player != "ann" {
		t.Errorf("playtime = %+v, want only ann", pt)
	}
	st := s.Stats(3, time.UTC, nil)
	if len(st) != 1 || st[0].Players != 1 || st[0].Visits != 1 || st[0].PlayerSeconds != 2*3600 {
		t.Errorf("stats = %+v, want ann alone", st)
	}
	for _, e := range s.RecentAllowed(10, "", func(string) bool { return true }) {
		if e.Actor == "76561198036869882" {
			t.Errorf("the feed still shows %+v", e)
		}
	}
	if all, _ := s.Query(Filter{Actor: "76561198036869882"}, 0, 10); len(all) != 2 {
		t.Errorf("the audit query lost the hidden player's events: %+v", all)
	}

	// it survives a restart, and showing the player again brings everything back
	re, _, _ := newStore(t, 0)
	if err := re.LoadHidden(hidden); err != nil {
		t.Fatal(err)
	}
	if got := re.HiddenPlayers(); len(got) != 1 || got[0] != "76561198036869882" {
		t.Errorf("hidden after reload = %v", got)
	}
	if err := s.ShowPlayer("76561198036869882"); err != nil {
		t.Fatal(err)
	}
	if len(s.Playtime()) != 2 || len(s.HiddenPlayers()) != 0 {
		t.Errorf("showing the player did not restore the views: %+v", s.Playtime())
	}
}

func TestHiddenPlayersAreExact(t *testing.T) {
	s, clock, _ := newStore(t, 0)
	if err := s.LoadHidden(filepath.Join(t.TempDir(), "h.json")); err != nil {
		t.Fatal(err)
	}
	s.Record(KindJoin, "g", "Fiddler", "")
	s.Record(KindJoin, "g", "fiddler", "")
	*clock = clock.Add(time.Hour)
	if err := s.HidePlayer("fiddler"); err != nil {
		t.Fatal(err)
	}
	pt := s.Playtime()
	if len(pt) != 1 || pt[0].Player != "Fiddler" {
		t.Errorf("hiding fiddler also hid Fiddler: %+v", pt)
	}
}
