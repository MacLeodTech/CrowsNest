package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/macleodtech/crowsnest/internal/auth"
	"github.com/macleodtech/crowsnest/internal/history"
)

func hiddenHarness(t *testing.T, role auth.Role) (*testHarness, *history.Store) {
	t.Helper()
	h := newHarness(t, nil)
	store, err := history.Open(filepath.Join(t.TempDir(), "events.jsonl"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.LoadHidden(filepath.Join(t.TempDir(), "hidden.json")); err != nil {
		t.Fatal(err)
	}
	clock := time.Now().Add(-3 * time.Hour)
	store.Now = func() time.Time { return clock }
	store.Record(history.KindJoin, "windrose", "76561198036869882", "")
	store.Record(history.KindJoin, "windrose", "ann", "")
	clock = clock.Add(2 * time.Hour)
	store.Record(history.KindLeave, "windrose", "76561198036869882", "")
	store.Record(history.KindLeave, "windrose", "ann", "")
	h.App.History = store
	h.App.Auth.Sessions.Users = auth.Users{"tester": {Role: role}}
	return h, store
}

func playtimeNames(t *testing.T, h *testHarness) []string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.mux().ServeHTTP(rec, h.req("GET", "/api/activity?limit=20", nil))
	var out struct {
		Playtime []history.Playtime `json:"playtime"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range out.Playtime {
		names = append(names, p.Player)
	}
	return names
}

func TestHidePlayer_AdminHidesAndShows(t *testing.T) {
	h, store := hiddenHarness(t, auth.RoleAdmin)
	if got := playtimeNames(t, h); len(got) != 2 {
		t.Fatalf("before: %v", got)
	}
	rec := httptest.NewRecorder()
	h.mux().ServeHTTP(rec, h.authedReq("POST", "/api/players/hide", []byte(`{"player":" 76561198036869882 "}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("hide = %d: %s", rec.Code, rec.Body)
	}
	if got := playtimeNames(t, h); len(got) != 1 || got[0] != "ann" {
		t.Errorf("after hiding: %v, want only ann", got)
	}
	if all, _ := store.Query(history.Filter{Actor: "76561198036869882"}, 0, 10); len(all) != 2 {
		t.Errorf("the log lost events: %+v", all)
	}
	if ev := store.Recent(1, ""); len(ev) != 1 || ev[0].Kind != history.KindSettings || ev[0].Actor != "tester" {
		t.Errorf("the hide was not recorded: %+v", ev)
	}
	rec = httptest.NewRecorder()
	h.mux().ServeHTTP(rec, h.req("GET", "/api/players/hidden", nil))
	if rec.Code != http.StatusOK || rec.Body.String() == "" {
		t.Fatalf("list = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.mux().ServeHTTP(rec, h.authedReq("POST", "/api/players/show", []byte(`{"player":"76561198036869882"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("show = %d", rec.Code)
	}
	if got := playtimeNames(t, h); len(got) != 2 {
		t.Errorf("after showing: %v", got)
	}
}

// Hiding is an admin action that needs the CSRF token, like every other change.
func TestHidePlayer_NeedsAdminAndCSRF(t *testing.T) {
	h, _ := hiddenHarness(t, auth.RolePlayer)
	for _, path := range []string{"/api/players/hide", "/api/players/show"} {
		rec := httptest.NewRecorder()
		h.mux().ServeHTTP(rec, h.authedReq("POST", path, []byte(`{"player":"ann"}`)))
		if rec.Code != http.StatusForbidden {
			t.Errorf("player %s = %d, want 403", path, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.mux().ServeHTTP(rec, h.req("GET", "/api/players/hidden", nil))
	if rec.Code != http.StatusForbidden {
		t.Errorf("player list = %d, want 403", rec.Code)
	}
	h.App.Auth.Sessions.Users = auth.Users{"tester": {Role: auth.RoleAdmin}}
	rec = httptest.NewRecorder()
	h.mux().ServeHTTP(rec, h.req("POST", "/api/players/hide", []byte(`{"player":"ann"}`))) // no CSRF header
	if rec.Code != http.StatusForbidden {
		t.Errorf("hide without the CSRF token = %d, want 403", rec.Code)
	}
	if got := playtimeNames(t, h); len(got) != 2 {
		t.Errorf("a refused request still hid someone: %v", got)
	}
}

func TestHidePlayer_RejectsBadNames(t *testing.T) {
	h, _ := hiddenHarness(t, auth.RoleAdmin)
	long := `{"player":"` + strings.Repeat("x", maxPlayerNameLen+1) + `"}`
	for _, body := range []string{`{}`, `{"player":"  "}`, `{"player":"a\u0000b"}`, `not json`, long} {
		rec := httptest.NewRecorder()
		h.mux().ServeHTTP(rec, h.authedReq("POST", "/api/players/hide", []byte(body)))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%.40q = %d, want 400", body, rec.Code)
		}
	}
}

// A Google-only admin cannot set a first password in the page (setting one asks for the current one), so every
// refusal and the banner must name the host command that can.
func TestNoPasswordMessageNamesTheCommand(t *testing.T) {
	msg := noPasswordMessage("scott", "deleting data")
	for _, want := range []string{"crowsnest set-password scott", "deleting data"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q lacks %q", msg, want)
		}
	}
	if strings.Contains(msg, "Settings, Users") {
		t.Error("message still points at a Settings pane that cannot set a first password")
	}
}
