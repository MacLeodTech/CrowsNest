package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A stand-in iptables that keeps its rules in a file: -C is true if the rule is there, -I/-A add it, -D removes it.
const fakeIptables = `#!/usr/bin/env bash
db="$FAKE_RULES"; op=$1; shift
chain=$1; shift
[ "$op" = -I ] && [ "$1" = 2 ] && shift
rule="$chain $*"
case $op in
  -C) grep -qxF "$rule" "$db" 2>/dev/null ;;
  -I|-A) echo "$rule" >> "$db" ;;
  -D) grep -vxF "$rule" "$db" > "$db.n"; mv "$db.n" "$db" ;;
esac
`

func fwRun(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	bin := filepath.Join(dir, "bin")
	_ = os.MkdirAll(bin, 0o755)
	ipt := filepath.Join(bin, "iptables")
	if err := os.WriteFile(ipt, []byte(fakeIptables), 0o755); err != nil { // #nosec G306 -- a test helper script
		t.Fatal(err)
	}
	sc := filepath.Join(bin, "systemctl")
	if err := os.WriteFile(sc, []byte("#!/bin/sh\necho \"$@\" >> \"$FAKE_RULES.systemctl\"\n"), 0o755); err != nil { // #nosec G306
		t.Fatal(err)
	}
	cmd := exec.Command("bash", append([]string{"../../quickstart/lan-firewall.sh"}, args...)...)
	cmd.Env = append(os.Environ(), "IPTABLES="+ipt, "SYSTEMCTL="+sc, "FAKE_RULES="+filepath.Join(dir, "rules"),
		"CROWSNEST_FW_DIR="+filepath.Join(dir, "etc"), "SYSTEMD_DIR="+filepath.Join(dir, "units"), "CROWSNEST_FW_LIB="+filepath.Join(dir, "lib"))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func rulesOf(t *testing.T, dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, "rules"))
	return string(b)
}

func TestLanFirewall_AddsThreeRulesOnceAndKeepsThem(t *testing.T) {
	d := t.TempDir()
	for i := 0; i < 2; i++ { // the second run must change nothing
		if out, err := fwRun(t, d, "10.0.1.17"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	got := rulesOf(t, d)
	for _, want := range []string{"INPUT -s 10.0.1.17 -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT", "INPUT -s 10.0.1.17 -j DROP", "DOCKER-USER -s 10.0.1.17 -j DROP"} {
		if strings.Count(got, want+"\n") != 1 {
			t.Errorf("want exactly one %q in:\n%s", want, got)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(d, "etc", "lan-firewall.addrs")); strings.TrimSpace(string(b)) != "10.0.1.17" {
		t.Errorf("address list: %q", b)
	}
	if _, err := os.Stat(filepath.Join(d, "units", "crowsnest-lan-firewall.service")); err != nil {
		t.Errorf("no boot unit: %v", err)
	}
	// at boot the unit re-applies the list: wipe the rules, apply-only restores them
	_ = os.Remove(filepath.Join(d, "rules"))
	if out, err := fwRun(t, d, "--apply-only"); err != nil || !strings.Contains(rulesOf(t, d), "INPUT -s 10.0.1.17 -j DROP") {
		t.Fatalf("apply-only: %v\n%s", err, out)
	}
}

func TestLanFirewall_RemoveTakesItAllAway(t *testing.T) {
	d := t.TempDir()
	if _, err := fwRun(t, d, "10.0.1.17", "10.0.1.18"); err != nil {
		t.Fatal(err)
	}
	if out, err := fwRun(t, d, "--remove", "10.0.1.17"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got := rulesOf(t, d)
	if strings.Contains(got, "10.0.1.17") || !strings.Contains(got, "10.0.1.18") {
		t.Errorf("remove touched the wrong address:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(d, "units", "crowsnest-lan-firewall.service")); err != nil {
		t.Errorf("the unit must stay while an address is left: %v", err)
	}
	if _, err := fwRun(t, d, "--remove", "10.0.1.18"); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(rulesOf(t, d)) != "" {
		t.Errorf("rules left behind:\n%s", rulesOf(t, d))
	}
	if _, err := os.Stat(filepath.Join(d, "units", "crowsnest-lan-firewall.service")); err == nil {
		t.Error("the boot unit must go when no address is left")
	}
}

func TestLanFirewall_RefusesWhatIsNotAnAddress(t *testing.T) {
	d := t.TempDir()
	for _, bad := range []string{"10.0.1", "10.0.1.256", "a;rm -rf /", "10.0.1.1/24"} {
		if _, err := fwRun(t, d, bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
	if strings.TrimSpace(rulesOf(t, d)) != "" {
		t.Errorf("a refused address still changed the rules:\n%s", rulesOf(t, d))
	}
}

func TestLanFirewall_RemoveNeedsAnAddress(t *testing.T) {
	if _, err := fwRun(t, t.TempDir(), "--remove"); err == nil {
		t.Error("--remove with no address must be refused, not remove everything")
	}
}
