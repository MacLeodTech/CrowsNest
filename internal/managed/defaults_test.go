package managed

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/macleodtech/crowsnest/internal/config"
	"github.com/macleodtech/crowsnest/internal/dockerctl"
	"github.com/macleodtech/crowsnest/internal/games"
	"github.com/macleodtech/crowsnest/internal/modules"
)

// "Use defaults" on the Games page sends nothing but a module and an id. Every bundled game that needs no policy
// exception must come up from exactly that, under the policy a fresh quickstart ships with, with every password it
// needs made up for it: a game that cannot would leave the one-click path broken for whoever picks it.
func TestEveryBundledGameEnablesFromNothingButAModuleAndAnId(t *testing.T) {
	pol, err := os.ReadFile("../../quickstart/policy/policy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// The test binaries register fixture modules beside the real ones; the games that ship are the folders here.
	shipped, err := os.ReadDir("../modules/bundled")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range shipped {
		mf, ok := modules.Bundled().Manifest(e.Name())
		if !ok || mf.NeedsException() {
			continue
		}
		n++
		t.Run(mf.ID, func(t *testing.T) {
			dir := t.TempDir()
			pf := filepath.Join(dir, "policy.yaml")
			if err := os.WriteFile(pf, pol, 0o600); err != nil {
				t.Fatal(err)
			}
			reg, _ := games.NewRegistry(nil)
			fd := &fakeDocker{have: map[string]bool{}, running: map[string]bool{}, digests: map[string]string{}}
			m := &Manager{
				Dir: filepath.Join(dir, "managed"), PolicyFile: pf,
				Platform: modules.Platform{GamesRoot: "/srv/games", HostIP: "0.0.0.0"},
				Modules:  modules.Bundled(), Config: &config.Config{},
				Docker: fd, Wire: &dockerctl.Client{}, Registry: reg, Settle: time.Second,
			}
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			if err := m.Restore(ctx); err != nil {
				t.Fatal(err)
			}
			if err := m.SetAllowed(mf.ID, true); err != nil {
				t.Fatal(err)
			}
			req := Request{ID: mf.ID, Module: mf.ID}
			plan, err := m.Preview(req)
			if err != nil {
				t.Fatalf("preview with defaults: %v", err)
			}
			if !plan.Fits {
				t.Fatalf("defaults do not fit the quickstart policy: %s", plan.Reason)
			}
			made, err := m.EnableGenerated(req)
			if err != nil {
				t.Fatalf("enable with defaults: %v", err)
			}
			for _, o := range mf.Options {
				if o.Secret && (o.Generate || o.Required || o.ManagedRequired) && made[o.Key] == "" {
					t.Errorf("secret %s was not made up", o.Key)
				}
			}
			waitState(t, m, mf.ID, "ready")
		})
	}
	if n == 0 {
		t.Fatal("no bundled module was checked")
	}
}
