package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"

	"github.com/macleodtech/crowsnest/internal/atomicfile"
)

// Hidden players: an admin can take a player out of the dashboard's time aboard, play stats and join and leave
// lines (a Steam ID that never resolved to a name, a test account). The events stay in the log, so the audit view
// and export are whole, and the player can be shown again. Names match exactly, as the log records them.

// LoadHidden reads the hidden-players file and keeps writing changes to it. A missing file is an empty list.
func (s *Store) LoadHidden(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hiddenPath = path
	s.hidden = map[string]bool{}
	data, err := os.ReadFile(path) // #nosec G304 -- operator-configured state folder
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("history: read %s: %w", path, err)
	}
	var names []string
	if err := json.Unmarshal(data, &names); err != nil {
		return fmt.Errorf("history: %s: %w", path, err)
	}
	for _, n := range names {
		s.hidden[n] = true
	}
	return nil
}

// HidePlayer leaves the player out of the dashboard's views from now on.
func (s *Store) HidePlayer(name string) error { return s.setHidden(name, true) }

// ShowPlayer undoes HidePlayer.
func (s *Store) ShowPlayer(name string) error { return s.setHidden(name, false) }

// HiddenPlayers lists the hidden players, sorted.
func (s *Store) HiddenPlayers() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hiddenList()
}

func (s *Store) hiddenList() []string {
	out := make([]string, 0, len(s.hidden))
	for n := range s.hidden {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func (s *Store) setHidden(name string, hide bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hidden == nil {
		s.hidden = map[string]bool{}
	}
	had := s.hidden[name]
	if hide {
		s.hidden[name] = true
	} else {
		delete(s.hidden, name)
	}
	if s.hiddenPath == "" {
		return nil
	}
	data, err := json.Marshal(s.hiddenList())
	if err == nil {
		err = atomicfile.Write(s.hiddenPath, data, 0o600)
	}
	if err != nil { // keep memory and disk the same
		if had {
			s.hidden[name] = true
		} else {
			delete(s.hidden, name)
		}
		return fmt.Errorf("history: save hidden players: %w", err)
	}
	return nil
}

// hiddenVisit reports whether e is a join or leave of a hidden player. Caller holds s.mu.
func (s *Store) hiddenVisit(e Event) bool {
	return (e.Kind == KindJoin || e.Kind == KindLeave) && s.hidden[e.Actor]
}
