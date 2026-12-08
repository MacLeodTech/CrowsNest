package modules

import (
	"fmt"
	"regexp"
	"strings"
)

// ExtraEnvOption is the reserved option an operator uses to give one game extra environment variables, one
// NAME=value per line. It never overrides what the module sets, and it is not a place for secrets: the value is
// kept with the game's other options.
const ExtraEnvOption = "extra_env"

const (
	maxExtraEnvEntries = 64
	maxExtraEnvValue   = 512
	// MaxExtraEnvBytes bounds the whole option.
	MaxExtraEnvBytes = 8192
)

var extraEnvName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// blockedEnvPrefixes and blockedEnv are names a game's extra environment may not set: they change how the
// process loads code or find its programs, or belong to CrowsNest and the guard.
var (
	blockedEnvPrefixes = []string{"CROWSNEST_", "GUARD_", "LD_", "DOCKER_"}
	blockedEnv         = map[string]bool{"PATH": true, "HOME": true, "SHELL": true, "BASH_ENV": true, "ENV": true}
)

// ParseExtraEnv checks the extra_env option and returns its NAME=value entries. Blank lines and lines starting
// with # are skipped. A name the module already sets (taken) or a name that is unsafe is an error, never ignored,
// so the form cannot appear to apply a value that is not used.
func ParseExtraEnv(s string, taken map[string]bool) ([]string, error) {
	if len(s) > MaxExtraEnvBytes {
		return nil, fmt.Errorf("extra environment: at most %d characters", MaxExtraEnvBytes)
	}
	var out []string
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, val, ok := strings.Cut(line, "=")
		name = strings.TrimSpace(name)
		if !ok || !extraEnvName.MatchString(name) {
			return nil, fmt.Errorf("extra environment: %q must look like NAME=value (name in capitals, digits and _)", truncate(line))
		}
		if blockedEnv[name] {
			return nil, fmt.Errorf("extra environment: %s cannot be set", name)
		}
		for _, p := range blockedEnvPrefixes {
			if strings.HasPrefix(name, p) {
				return nil, fmt.Errorf("extra environment: names starting with %s cannot be set", p)
			}
		}
		if taken[name] {
			return nil, fmt.Errorf("extra environment: %s is already set by the module (use its own option instead)", name)
		}
		if seen[name] {
			return nil, fmt.Errorf("extra environment: %s is listed twice", name)
		}
		val = strings.TrimSpace(val)
		if len(val) > maxExtraEnvValue || strings.ContainsFunc(val, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return nil, fmt.Errorf("extra environment: %s: values are at most %d characters with no control characters", name, maxExtraEnvValue)
		}
		seen[name] = true
		out = append(out, name+"="+val)
		if len(out) > maxExtraEnvEntries {
			return nil, fmt.Errorf("extra environment: at most %d variables", maxExtraEnvEntries)
		}
	}
	return out, nil
}

func truncate(s string) string {
	if len(s) > 40 {
		return s[:40] + "…"
	}
	return s
}

// moduleEnvNames lists the variable names a module's runtime already sets, plus the ones Render always adds.
func moduleEnvNames(rt Runtime) map[string]bool {
	taken := map[string]bool{"TZ": true}
	for _, e := range rt.Env {
		if n, _, ok := strings.Cut(e, "="); ok {
			taken[n] = true
		}
	}
	return taken
}

// ValidateExtraEnv is ParseExtraEnv for a module's manifest, for callers that have not rendered yet.
func (m *Manifest) ValidateExtraEnv(s string) error {
	_, err := ParseExtraEnv(s, moduleEnvNames(m.Runtime))
	return err
}
