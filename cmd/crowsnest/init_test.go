package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/macleodtech/crowsnest/internal/config"
	"github.com/macleodtech/crowsnest/internal/dockerguard"
	"github.com/macleodtech/crowsnest/internal/managed"
	"github.com/macleodtech/crowsnest/internal/modules"
)

type chownCall struct {
	path     string
	uid, gid int
}

// initIn runs init in a temp folder with a plain file standing in for the Docker socket and chown recorded.
func initIn(t *testing.T, dir string, args ...string) (string, []chownCall, error) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "docker.sock")
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var calls []chownCall
	var out bytes.Buffer
	r := &initRun{out: &out, chown: func(p string, u, g int) error {
		calls = append(calls, chownCall{p, u, g})
		return nil
	}}
	err := r.run(append([]string{"--dir", dir, "--socket", sock, "--tag", "1.2.3"}, args...))
	return out.String(), calls, err
}

func TestInitWritesAStackThatLoadsAndAdmitsTheBundledGames(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := initIn(t, dir); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(filepath.Join(dir, "config.yaml"))
	if err != nil {
		t.Fatalf("config.yaml: %v", err)
	}
	want := filepath.Join(dir, "games")
	if cfg.Platform.GamesRoot != want {
		t.Fatalf("config games_root = %q, want %q", cfg.Platform.GamesRoot, want)
	}

	// Resolve the policy the way the guard does: the file, the bundled modules' defaults and allowed.json.
	d := modules.PolicyDefaults(modules.PlatformFrom(cfg.Platform))
	if d.Allowed, err = dockerguard.ReadAllowed(filepath.Join(dir, "data", "managed", "allowed.json")); err != nil {
		t.Fatal(err)
	}
	pol, _, err := dockerguard.LoadPolicyDefaults(filepath.Join(dir, "policy", "policy.yaml"), d, nil)
	if err != nil {
		t.Fatalf("policy.yaml: %v", err)
	}
	if pol.GamesRoot != want {
		t.Fatalf("policy games_root = %q, want %q: the two must agree", pol.GamesRoot, want)
	}
	if !pol.Exec {
		t.Error("exec must be on: every bundled game declares a backup command, and the guard refuses the game without it")
	}
	// Every bundled game's own published ports are admitted, whatever the modules declare today.
	n := 0
	for _, m := range modules.Bundled().Manifests() {
		for _, p := range m.Runtime.Ports {
			n++
			proto := p.Proto
			if proto == "" {
				proto = "udp"
			}
			if !pol.PortAllowed("0.0.0.0", strconv.Itoa(p.Port), proto) {
				t.Errorf("%s: port %d/%s is not admitted", m.ID, p.Port, proto)
			}
		}
	}
	if n == 0 {
		t.Fatal("no bundled module declares a port; the check above proved nothing")
	}
	// ...and nothing else is.
	for _, p := range []struct{ port, proto string }{{"22", "tcp"}, {"5000", "tcp"}, {"80", "tcp"}, {"2375", "tcp"}} {
		if pol.PortAllowed("0.0.0.0", p.port, p.proto) {
			t.Errorf("port %s/%s is admitted by a fresh install", p.port, p.proto)
		}
	}
}

func TestInitEnvAndOwnership(t *testing.T) {
	dir := t.TempDir()
	_, calls, err := initIn(t, dir, "--bind", "0.0.0.0", "--tz", "America/Toronto")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	env := string(b)
	sockGID := os.Getgid() // the stand-in socket was created by this process
	for _, w := range []string{"CROWSNEST_TAG=1.2.3", "TZ=America/Toronto", "CROWSNEST_BIND=0.0.0.0", "DOCKER_GID=" + strconv.Itoa(sockGID)} {
		if !strings.Contains(env, "\n"+w+"\n") && !strings.HasPrefix(env, w+"\n") {
			t.Errorf(".env lacks %q:\n%s", w, env)
		}
	}
	if fi, _ := os.Stat(filepath.Join(dir, ".env")); fi.Mode().Perm() != 0o600 {
		t.Errorf(".env mode = %v, want 0600", fi.Mode().Perm())
	}
	owned := map[string]int{}
	for _, c := range calls {
		owned[strings.TrimPrefix(c.path, dir+"/")] = c.uid
	}
	for _, p := range []string{"data", "data/managed", "data/modules", "games", "data/managed/allowed.json"} {
		if owned[p] != 1000 {
			t.Errorf("%s should be handed to uid 1000, got %v", p, owned[p])
		}
	}
}

func TestInitNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	mine := filepath.Join(dir, "policy")
	if err := os.MkdirAll(mine, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mine, "policy.yaml"), []byte("games_root: /mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, err := initIn(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(mine, "policy.yaml"))
	if string(b) != "games_root: /mine\n" {
		t.Fatalf("an existing policy was changed: %q", b)
	}
	if !strings.Contains(out, "kept") {
		t.Errorf("the output should say what was kept:\n%s", out)
	}
	// A second run changes nothing.
	if _, _, err := initIn(t, dir, "--tag", "9.9.9"); err != nil {
		t.Fatal(err)
	}
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	if !strings.Contains(string(env), "CROWSNEST_TAG=1.2.3") {
		t.Fatalf("a second run changed .env:\n%s", env)
	}
}

func TestInitGamesAndExecFlags(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := initIn(t, dir, "--games", "valheim", "--exec=false"); err != nil {
		t.Fatal(err)
	}
	a, err := dockerguard.ReadAllowed(filepath.Join(dir, "data", "managed", "allowed.json"))
	if err != nil || len(a) != 1 || a[0] != "valheim" {
		t.Fatalf("allowed = %v, %v", a, err)
	}
	pol, err := dockerguard.LoadPolicy(filepath.Join(dir, "policy", "policy.yaml"))
	if err != nil || pol.Exec {
		t.Fatalf("--exec=false should turn it off: %v %v", pol, err)
	}

	none := t.TempDir()
	if _, _, err := initIn(t, none, "--games", "none"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(none, "data", "managed", "allowed.json")); !os.IsNotExist(err) {
		t.Errorf("--games none should write no allowed.json: %v", err)
	}
}

func TestInitRejectsBadInput(t *testing.T) {
	for _, args := range [][]string{
		{"--games", "valheim,notagame"},
		{"--games-root", "relative/path"},
		{"--games-root", "/srv/games\nexec: true"},
		{"--games-root", "/"},
		{"--games-root", "/srv/../etc"},
		{"--tz", "UTC\nDOCKER_GID=0"},
		{"--bind", "0.0.0.0\nX=1"},
		{"--tag", "x y"},
		{"stray"},
	} {
		dir := t.TempDir()
		if _, _, err := initIn(t, dir, args...); err == nil {
			t.Errorf("init %v should be refused", args)
		}
		if _, err := os.Stat(filepath.Join(dir, "compose.yaml")); err == nil {
			t.Errorf("init %v refused but still wrote files", args)
		}
	}
}

// The templates are the quickstart folder's own files; init edits them by exact line, so a reshaped template must
// fail here rather than on someone's first install.
func TestInitTemplatesStillHaveTheLinesItEdits(t *testing.T) {
	if _, _, err := initIn(t, t.TempDir(), "--exec=false"); err != nil {
		t.Fatal(err)
	}
}

// compose.yaml and .env in one folder, everything else in another (a compose_includes stack with its data elsewhere).
func TestInitSplitsComposeFolderFromConfigFolder(t *testing.T) {
	stack, cfgDir := t.TempDir(), filepath.Join(t.TempDir(), "crowsnest")
	if _, _, err := initIn(t, stack, "--config-dir", cfgDir); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"compose.yaml", ".env"} {
		if _, err := os.Stat(filepath.Join(stack, p)); err != nil {
			t.Errorf("%s should be in the compose folder: %v", p, err)
		}
	}
	for _, p := range []string{"config.yaml", "policy/policy.yaml", "data/managed/allowed.json", "games", "lan-firewall.sh"} {
		if _, err := os.Stat(filepath.Join(cfgDir, p)); err != nil {
			t.Errorf("%s should be in the config folder: %v", p, err)
		}
		if _, err := os.Stat(filepath.Join(stack, p)); err == nil {
			t.Errorf("%s leaked into the compose folder", p)
		}
	}
	env, _ := os.ReadFile(filepath.Join(stack, ".env"))
	if !strings.Contains(string(env), "\nCROWSNEST_DIR="+cfgDir+"\n") {
		t.Errorf(".env does not point at the config folder:\n%s", env)
	}
	cfg, err := config.Load(filepath.Join(cfgDir, "config.yaml"))
	if err != nil || cfg.Platform.GamesRoot != filepath.Join(cfgDir, "games") {
		t.Fatalf("games_root = %q, %v", cfg.Platform.GamesRoot, err)
	}
}

// compose.yaml reads every host file through CROWSNEST_DIR, so the split above is what it mounts.
func TestQuickstartComposeMountsThroughCrowsnestDir(t *testing.T) {
	b, err := os.ReadFile("../../quickstart/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "- ./") || strings.HasPrefix(l, "- ../") {
			t.Errorf("a mount ignores CROWSNEST_DIR: %s", l)
		}
	}
}

// The docs say `docker compose exec crowsnest crowsnest doctor`; the binary lives in /app, which is not on PATH.
// (CI's quickstart job runs that very command; this catches the Dockerfile line going missing sooner.)
func TestDockerfilePutsTheBinaryOnPath(t *testing.T) {
	b, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "ln -s /app/crowsnest /usr/local/bin/crowsnest") {
		t.Fatal("the runtime image does not put crowsnest on PATH, so `docker compose exec crowsnest crowsnest doctor` fails")
	}
}

// The point of init: right after it, every bundled game can be added from the Games page. Ports are not enough (the
// first version of init left exec off, and each game's backup command made the panel refuse it), so ask the panel's
// own fit check, which judges a game against the generated policy the way the guard will.
func TestInitEveryBundledGameFitsTheGeneratedPolicy(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := initIn(t, dir); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(filepath.Join(dir, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m := &managed.Manager{
		Dir: filepath.Join(dir, "data", "managed"), PolicyFile: filepath.Join(dir, "policy", "policy.yaml"),
		Platform: modules.PlatformFrom(cfg.Platform), Modules: modules.Bundled(), Config: cfg,
	}
	allowed, err := dockerguard.ReadAllowed(filepath.Join(dir, "data", "managed", "allowed.json"))
	if err != nil || len(allowed) == 0 {
		t.Fatalf("allowed = %v, %v", allowed, err)
	}
	n := 0
	for _, mi := range m.Catalogue() {
		if !slices.Contains(allowed, mi.ID) { // the test binary registers extra fixture modules; init allows only its own
			continue
		}
		n++
		if !mi.Allowed || mi.Fits == nil || !*mi.Fits {
			t.Errorf("%s is not ready to add after init: allowed=%v fits=%v reason=%q", mi.ID, mi.Allowed, mi.Fits, mi.Reason)
		}
	}
	if n == 0 {
		t.Fatal("no bundled modules were checked")
	}
}

func TestInitGamesDefaultLeavesOutWhatNeedsAnException(t *testing.T) {
	var needs, plain []string
	for _, m := range modules.Bundled().Manifests() {
		if m.NeedsException() {
			needs = append(needs, m.ID)
		} else {
			plain = append(plain, m.ID)
		}
	}
	if !slices.Contains(needs, "windrose") || len(plain) == 0 {
		t.Fatalf("test premise changed: needs an exception %v, does not %v", needs, plain)
	}
	def, err := parseGamesFlag("default")
	if err != nil || !slices.Equal(def, plain) {
		t.Fatalf("default = %v, %v; want %v", def, err, plain)
	}
	all, err := parseGamesFlag("all")
	if err != nil || !slices.Contains(all, "windrose") {
		t.Fatalf("all = %v, %v", all, err)
	}
	out, _, err := initIn(t, t.TempDir())
	if err != nil || !strings.Contains(out, "Not allowed: windrose") {
		t.Fatalf("init should say why windrose is not allowed: %v\n%s", err, out)
	}
}
