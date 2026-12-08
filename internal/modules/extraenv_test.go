package modules

import (
	"slices"
	"strings"
	"testing"

	"github.com/macleodtech/crowsnest/internal/config"
)

func TestExtraEnvReachesTheContainer(t *testing.T) {
	r := renderBundled(t, config.GameConfig{ID: "palworld", Options: map[string]string{
		ExtraEnvOption: "# camps\nBASE_CAMP_WORKER_MAX_NUM=18\n\nBASE_CAMP_MAX_NUM_IN_GUILD=10\nNOTE=a$b",
	}})
	for _, want := range []string{"BASE_CAMP_WORKER_MAX_NUM=18", "BASE_CAMP_MAX_NUM_IN_GUILD=10", "NOTE=a$$b"} {
		if !slices.Contains(r.Service.Environment, want) {
			t.Errorf("service env lacks %q: %v", want, r.Service.Environment)
		}
	}
	spec, err := r.Spec(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(spec.Env, "BASE_CAMP_WORKER_MAX_NUM=18") || !slices.Contains(spec.Env, "NOTE=a$b") {
		t.Errorf("container env: %v", spec.Env)
	}
}

func TestExtraEnvRefusals(t *testing.T) {
	taken := map[string]bool{"PORT": true, "TZ": true}
	for in, why := range map[string]string{
		"PORT=1":                        "already set by the module",
		"TZ=UTC":                        "already set by the module",
		"LD_PRELOAD=/x.so":              "cannot be set",
		"PATH=/tmp":                     "cannot be set",
		"CROWSNEST_SECRET=1":            "cannot be set",
		"GUARD_SCOPES=[]":               "cannot be set",
		"lower=1":                       "must look like",
		"NOEQUALS":                      "must look like",
		"A=1\nA=2":                      "twice",
		"A=" + strings.Repeat("x", 600): "at most",
		"A=b\x01c":                      "control",
	} {
		if _, err := ParseExtraEnv(in, taken); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("ParseExtraEnv(%q) = %v, want an error containing %q", in, err, why)
		}
	}
	// A module's own env cannot be overridden through the form when rendering either.
	m, _ := Bundled().Manifest("palworld")
	if _, err := m.Render(config.GameConfig{ID: "palworld", Options: map[string]string{ExtraEnvOption: "PORT=1"}}, labTestPlatform); err == nil {
		t.Error("render accepted an override of PORT")
	}
}
