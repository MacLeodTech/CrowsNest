package web

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/macleodtech/crowsnest/internal/auth"
)

func TestManagedRepairIsAdminAndCSRF(t *testing.T) {
	h := newHarness(t, nil)
	h.App.Managed = &fakeManaged{}
	do := func(r *http.Request) int {
		rec := httptest.NewRecorder()
		h.mux().ServeHTTP(rec, r)
		return rec.Code
	}
	h.App.Auth.Sessions.Users = auth.Users{"tester": {Role: auth.RoleAdmin}}
	if c := do(h.authedReq("POST", "/api/managed/games/minecraft/repair", nil)); c != http.StatusAccepted {
		t.Errorf("admin repair = %d, want 202", c)
	}
	if c := do(h.req("POST", "/api/managed/games/minecraft/repair", nil)); c != http.StatusForbidden {
		t.Errorf("repair without the CSRF header = %d, want 403", c)
	}
	h.App.Auth.Sessions.Users = auth.Users{"tester": {Role: auth.RolePlayer}}
	if c := do(h.authedReq("POST", "/api/managed/games/minecraft/repair", nil)); c != http.StatusForbidden {
		t.Errorf("player repair = %d, want 403", c)
	}
}
