package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/macleodtech/crowsnest/internal/history"
)

const maxPlayerNameLen = 128

// Hidden players: admins can take a player out of the dashboard's time aboard, play stats and the join and leave
// lines. It only changes what the dashboard shows. The activity log and the audit view keep every event, and each
// hide or show is recorded in them.

// readPlayerName decodes {"player": "..."} and checks it is a plausible name as the log records them.
func readPlayerName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var b struct {
		Player string `json:"player"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&b); err != nil {
		http.Error(w, "send {\"player\": \"name\"}", http.StatusBadRequest)
		return "", false
	}
	name := strings.TrimSpace(b.Player)
	if name == "" || utf8.RuneCountInString(name) > maxPlayerNameLen || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		http.Error(w, "that is not a player name", http.StatusBadRequest)
		return "", false
	}
	return name, true
}

func (a *App) handleHiddenPlayers(w http.ResponseWriter, r *http.Request) {
	list := []string{}
	if a.History != nil {
		list = a.History.HiddenPlayers()
	}
	writeJSON(w, http.StatusOK, map[string]any{"players": list})
}

func (a *App) handleHidePlayer(w http.ResponseWriter, r *http.Request) { a.setPlayerHidden(w, r, true) }
func (a *App) handleShowPlayer(w http.ResponseWriter, r *http.Request) {
	a.setPlayerHidden(w, r, false)
}

func (a *App) setPlayerHidden(w http.ResponseWriter, r *http.Request, hide bool) {
	if a.History == nil {
		http.Error(w, "no activity log is configured", http.StatusNotFound)
		return
	}
	name, ok := readPlayerName(w, r)
	if !ok {
		return
	}
	var err error
	verb := "showed"
	if hide {
		verb = "hid"
		err = a.History.HidePlayer(name)
	} else {
		err = a.History.ShowPlayer(name)
	}
	if err != nil {
		http.Error(w, "could not save that", http.StatusInternalServerError)
		return
	}
	a.History.Record(history.KindSettings, "", actor(r), verb+" player "+name+" on the dashboard")
	writeJSON(w, http.StatusOK, map[string]any{"players": a.History.HiddenPlayers()})
}
