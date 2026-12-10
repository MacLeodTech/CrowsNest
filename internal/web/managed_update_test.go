package web

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/macleodtech/crowsnest/internal/auth"
)

type updatesManaged struct {
	*fakeManaged
	ups map[string]bool
}

func (u updatesManaged) UpdatesAvailable() map[string]bool { return u.ups }

func TestListGamesFlagsAnUpdateForAdminsOnly(t *testing.T) {
	h := newHarness(t, nil)
	first := h.App.Registry.All()[0].ID
	h.App.Managed = updatesManaged{&fakeManaged{}, map[string]bool{first: true}}
	get := func(role auth.Role) (string, []gameSummary) {
		h.App.Auth.Sessions.Users = auth.Users{"tester": {Role: role}}
		rec := httptest.NewRecorder()
		h.mux().ServeHTTP(rec, h.req("GET", "/api/games", nil))
		var out []gameSummary
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return rec.Body.String(), out
	}
	body, list := get(auth.RoleAdmin)
	flagged := 0
	for _, g := range list {
		if g.UpdateAvailable {
			flagged++
			if g.ID != first {
				t.Errorf("flagged %s", g.ID)
			}
		}
	}
	if flagged != 1 {
		t.Errorf("admin: %d flagged: %s", flagged, body)
	}
	if body, _ := get(auth.RolePlayer); strings.Contains(body, "update_available") {
		t.Errorf("a player is told about updates: %s", body)
	}
}
