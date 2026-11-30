package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/macleodtech/crowsnest/internal/dockerguard"
)

const exPolicy = "games_root: /srv/games\nexec: true\n"

func runAllow(t *testing.T, doc string, extra ...string) (string, string, error) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(f, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"allow-exception", "--file", f, "--name", "windrose", "--image", "docker.io/indifferentbroccoli/windrose-server-docker",
		"--network", "dockervlan=10.0.1.16", "--network", "crowsnest-games-net=192.168.0.50", "--secopt", "seccomp=unconfined"}, extra...)
	var out bytes.Buffer
	err := runPolicy(args, &out)
	b, _ := os.ReadFile(f)
	return string(b), out.String(), err
}

func TestAllowException_AddsOneExactException(t *testing.T) {
	got, _, err := runAllow(t, exPolicy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := dockerguard.ParsePolicy([]byte(got))
	if err != nil {
		t.Fatalf("result does not load: %v\n%s", err, got)
	}
	ex := p.ExceptionFor("windrose")
	if ex == nil || ex.Networks["dockervlan"][0] != "10.0.1.16" || ex.Networks["crowsnest-games-net"][0] != "192.168.0.50" || ex.SecOpts[0] != "seccomp=unconfined" {
		t.Fatalf("exception not as asked: %+v", ex)
	}
	if !strings.HasPrefix(got, exPolicy) {
		t.Errorf("the existing policy changed:\n%s", got)
	}
}

func TestAllowException_FitsUnderAnExistingList(t *testing.T) {
	for _, doc := range []string{exPolicy + "exceptions: []\n", exPolicy + "exceptions:\n  - name: other\n    image: docker.io/x/y\n"} {
		got, _, err := runAllow(t, doc)
		if err != nil {
			t.Fatal(err)
		}
		p, err := dockerguard.ParsePolicy([]byte(got))
		if err != nil || p.ExceptionFor("windrose") == nil {
			t.Fatalf("not added: %v\n%s", err, got)
		}
		if strings.Contains(doc, "other") && p.ExceptionFor("other") == nil {
			t.Fatalf("lost the existing exception:\n%s", got)
		}
	}
}

func TestAllowException_RefusesADuplicateAndBadInput(t *testing.T) {
	once, _, err := runAllow(t, exPolicy)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := runAllow(t, once)
	if err == nil || got != once {
		t.Fatalf("a second exception for the same name must be refused and leave the file alone: %v", err)
	}
	for _, bad := range [][]string{{"--network", "x=not-an-ip"}, {"--network", "bad name=10.0.0.1"}, {"--secopt", "a: b"}} {
		doc := exPolicy
		if g, _, err := runAllow(t, doc, bad...); err == nil || g != doc {
			t.Errorf("%v should be refused with the file untouched (err=%v)", bad, err)
		}
	}
}

func TestAllowException_LeavesAFileThatDoesNotLoad(t *testing.T) {
	doc := "games_root: relative/path\n"
	got, _, err := runAllow(t, doc)
	if err == nil || got != doc {
		t.Fatalf("a policy that does not load must be left alone: %v", err)
	}
}
