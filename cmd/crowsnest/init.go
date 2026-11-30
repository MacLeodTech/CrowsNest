package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/macleodtech/crowsnest/internal/modules"
	"github.com/macleodtech/crowsnest/quickstart"
)

const initUsage = `usage: crowsnest init [flags]

Writes a ready-to-run quickstart so a first install is "init, then docker compose up -d". compose.yaml and .env go
in --dir; config.yaml, policy/policy.yaml, data/ and games/ go in --config-dir. It never overwrites an existing file.

  --dir DIR          the compose folder: compose.yaml and .env (default: the current folder)
  --config-dir DIR   where the config, policy, data and games live (default: --dir). Set it to keep them apart from
                     the compose file, for example --config-dir "$USERDIR/crowsnest"; .env gets CROWSNEST_DIR for it
  --games-root PATH  where game data lives on the host (default: CONFIG_DIR/games)
  --games LIST       bundled games to allow, by id, comma separated; "default" (every bundled game that needs no
                     exception in the policy), "all" or "none". Allowing a game lets the guard accept that game's
                     own published ports and nothing else
  --exec=false       do not let games run the backup command their module declares (policy "exec: false"); the
                     bundled games then cannot be added, since each declares one
  --tag TAG          the release to run (default: this binary's own release, or "latest" for a dev build)
  --bind ADDR        the address the panel listens on (default 127.0.0.1; 0.0.0.0 only behind HTTPS or on a trusted LAN)
  --tz ZONE          timezone (default: $TZ, or UTC)
  --socket PATH      the Docker socket, whose group id the guard needs (default /var/run/docker.sock)

From the released image, with each folder mounted at the same path so the paths it writes are the host's own:

  docker run --rm --user 0 -v "$PWD":"$PWD" -w "$PWD" -v /var/run/docker.sock:/var/run/docker.sock:ro \
    ghcr.io/macleodtech/crowsnest:latest init
  (with --config-dir X, also mount it: -v X:X)`

// appUID is the uid the panel and the guard run as; the data and game folders must belong to it.
const appUID = 1000

var (
	// gamesRootRe is what a games folder may look like: it goes into YAML and a compose .env as is.
	gamesRootRe = regexp.MustCompile(`^/[A-Za-z0-9_./+@-]*$`)
	tzRe        = regexp.MustCompile(`^[A-Za-z0-9_/+-]+$`)
	bindRe      = regexp.MustCompile(`^[0-9A-Fa-f:.]+$`)
	tagRe       = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
)

// initRun is one `crowsnest init`; chown is replaceable so tests need no root.
type initRun struct {
	out   io.Writer
	chown func(path string, uid, gid int) error
	warns []string
}

func runInit(args []string, out io.Writer) error {
	return (&initRun{out: out, chown: os.Chown}).run(args)
}

func (r *initRun) run(args []string) error {
	fl := flag.NewFlagSet("init", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	dir := fl.String("dir", ".", "")
	configDir := fl.String("config-dir", "", "")
	gamesRoot := fl.String("games-root", "", "")
	games := fl.String("games", "default", "")
	withExec := fl.Bool("exec", true, "")
	tag := fl.String("tag", "", "")
	bind := fl.String("bind", "127.0.0.1", "")
	tz := fl.String("tz", envOr("TZ", "UTC"), "")
	socket := fl.String("socket", "/var/run/docker.sock", "")
	if err := fl.Parse(args); err != nil {
		return fmt.Errorf("%w\n\n%s", err, initUsage)
	}
	if fl.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q\n\n%s", fl.Arg(0), initUsage)
	}

	abs, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	cfgAbs := abs
	if *configDir != "" {
		if cfgAbs, err = filepath.Abs(*configDir); err != nil {
			return err
		}
	}
	if !gamesRootRe.MatchString(cfgAbs) {
		return fmt.Errorf("--config-dir %q must use letters, digits and _ . / + @ - only", cfgAbs)
	}
	if *gamesRoot == "" {
		*gamesRoot = filepath.Join(cfgAbs, "games")
	}
	if !gamesRootRe.MatchString(*gamesRoot) || filepath.Clean(*gamesRoot) != *gamesRoot || *gamesRoot == "/" {
		return fmt.Errorf("--games-root %q must be a clean absolute path using letters, digits and _ . / + @ - only", *gamesRoot)
	}
	if !tzRe.MatchString(*tz) {
		return fmt.Errorf("--tz %q is not a timezone name", *tz)
	}
	if !bindRe.MatchString(*bind) {
		return fmt.Errorf("--bind %q is not an address", *bind)
	}
	if *tag == "" {
		*tag = "latest"
		if v := versionString(); !strings.HasPrefix(v, "dev") {
			*tag = v
		}
	}
	if !tagRe.MatchString(*tag) {
		return fmt.Errorf("--tag %q is not an image tag", *tag)
	}
	allowed, err := parseGamesFlag(*games)
	if err != nil {
		return err
	}

	// Who owns a folder decides who owns the files in it meant to be edited by hand.
	ownerOf := func(d string) (int, int, error) {
		if _, err := os.Stat(d); errors.Is(err, fs.ErrNotExist) {
			// a folder init has to create belongs to whoever owns the place it goes, not to root
			p := filepath.Dir(d)
			for {
				if _, err := os.Stat(p); err == nil || filepath.Dir(p) == p {
					break
				}
				p = filepath.Dir(p)
			}
			if err := os.MkdirAll(d, 0o755); err != nil { // #nosec G301 -- the folder the operator asked for
				return 0, 0, err
			}
			if pfi, err := os.Stat(p); err == nil {
				if pst, ok := pfi.Sys().(*syscall.Stat_t); ok {
					r.own(d, int(pst.Uid), int(pst.Gid))
				}
			}
		}
		fi, err := os.Stat(d)
		if err != nil {
			return 0, 0, err
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			return 0, 0, errors.New("init needs a Linux host")
		}
		return int(st.Uid), int(st.Gid), nil
	}
	ownerUID, ownerGID, err := ownerOf(abs)
	if err != nil {
		return err
	}
	cfgUID, cfgGID, err := ownerOf(cfgAbs)
	if err != nil {
		return err
	}

	gid := "999"
	if sfi, err := os.Stat(*socket); err != nil {
		r.warn("cannot see the Docker socket %s (%v): DOCKER_GID is left at 999. Set it in .env: stat -c '%%g' /var/run/docker.sock", *socket, err)
	} else if sst, ok := sfi.Sys().(*syscall.Stat_t); ok {
		gid = strconv.Itoa(int(sst.Gid))
	}

	read := func(name string) (string, error) {
		b, err := fs.ReadFile(quickstart.Files, name)
		return string(b), err
	}
	compose, err := read("compose.yaml")
	if err != nil {
		return err
	}
	fw, err := read("lan-firewall.sh")
	if err != nil {
		return err
	}
	config, err := read("config.yaml")
	if err != nil {
		return err
	}
	policy, err := read("policy/policy.yaml")
	if err != nil {
		return err
	}
	env, err := read(".env.example")
	if err != nil {
		return err
	}
	if config, err = replaceOnce(config, "games_root: /srv/games", "games_root: "+*gamesRoot); err != nil {
		return fmt.Errorf("config.yaml template: %w", err)
	}
	if policy, err = replaceOnce(policy, "games_root: /srv/games", "games_root: "+*gamesRoot); err != nil {
		return fmt.Errorf("policy.yaml template: %w", err)
	}
	if !*withExec {
		if policy, err = replaceOnce(policy, "exec: true ", "exec: false"); err != nil {
			return fmt.Errorf("policy.yaml template: %w", err)
		}
	}
	for k, v := range map[string]string{"TZ": *tz, "DOCKER_GID": gid, "CROWSNEST_BIND": *bind, "CROWSNEST_TAG": *tag, "CROWSNEST_DIR": cfgAbs} {
		if env, err = setEnvLine(env, k, v); err != nil {
			return fmt.Errorf(".env template: %w", err)
		}
	}
	var allowedJSON []byte
	if len(allowed) > 0 {
		allowedJSON, err = json.MarshalIndent(map[string][]string{"modules": allowed}, "", "  ")
		if err != nil {
			return err
		}
		allowedJSON = append(allowedJSON, '\n')
	}

	// The panel and the guard run as uid 1000: the state and the games must be theirs.
	for _, d := range []string{"data", "data/managed", "data/modules"} {
		r.mkdir(filepath.Join(cfgAbs, d), 0o750, appUID, appUID)
	}
	r.mkdir(*gamesRoot, 0o755, appUID, appUID)
	r.mkdir(filepath.Join(cfgAbs, "policy"), 0o755, cfgUID, cfgGID)
	r.file(filepath.Join(abs, "compose.yaml"), compose, 0o644, ownerUID, ownerGID)
	r.file(filepath.Join(abs, ".env"), env, 0o600, ownerUID, ownerGID)
	r.file(filepath.Join(cfgAbs, "config.yaml"), config, 0o644, cfgUID, cfgGID)
	r.file(filepath.Join(cfgAbs, "policy", "policy.yaml"), policy, 0o644, cfgUID, cfgGID)
	// Only for a game that joins the LAN (Windrose): `sudo bash lan-firewall.sh <its address>`, shown on the Games page.
	r.file(filepath.Join(cfgAbs, "lan-firewall.sh"), fw, 0o755, cfgUID, cfgGID) // #nosec G302 -- a script the operator runs with bash
	if allowedJSON != nil {
		// What the Games page's switch writes: the guard then accepts each game's own ports, from its module.
		r.file(filepath.Join(cfgAbs, "data", "managed", "allowed.json"), string(allowedJSON), 0o644, appUID, appUID)
	}

	fmt.Fprintf(r.out, "\nGames allowed: %s. Games folder: %s. Release: %s. Panel listens on %s:5000.\nThe limits you may want to widen later are in %s.\n", describeGames(allowed), *gamesRoot, *tag, *bind, filepath.Join(cfgAbs, "policy", "policy.yaml"))
	for _, m := range modules.Bundled().Manifests() {
		if m.NeedsException() && !slices.Contains(allowed, m.ID) {
			fmt.Fprintf(r.out, "Not allowed: %s needs an exception in policy.yaml (a LAN address or a relaxed security profile) that only you can write on the host. Pick it on the Games page: it shows what it would allow and one command to run; see docs/modules.md. `init --games all` allows it without the exception.\n", m.ID)
		}
	}
	for _, w := range r.warns {
		fmt.Fprintln(r.out, "WARN  "+w)
	}
	fmt.Fprintf(r.out, "\nNext, in %s:\n  docker compose up -d\n  docker compose logs crowsnest      # the setup code for the first-run page\n  docker compose exec crowsnest crowsnest doctor\nThen open the panel, create the admin, and on Games press \"Add with defaults\" under a game.\n", abs)
	return nil
}

// parseGamesFlag turns --games into bundled module ids. "default" is every bundled game that fits the policy
// without an exception (one that needs a LAN address or a relaxed security profile can never be added from the page,
// so allowing it would only list a game that is refused), "all" is every bundled game and "none" is none.
func parseGamesFlag(v string) ([]string, error) {
	var known, plain []string
	for _, m := range modules.Bundled().Manifests() {
		known = append(known, m.ID)
		if !m.NeedsException() {
			plain = append(plain, m.ID)
		}
	}
	switch strings.TrimSpace(v) {
	case "none", "":
		return nil, nil
	case "default":
		return plain, nil
	case "all":
		return known, nil
	}
	var out []string
	for _, id := range strings.Split(v, ",") {
		id = strings.TrimSpace(id)
		if !slices.Contains(known, id) {
			return nil, fmt.Errorf("--games: %q is not a bundled game (have: %s)", id, strings.Join(known, ", "))
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out, nil
}

func describeGames(ids []string) string {
	if len(ids) == 0 {
		return "none (switch games on under Games)"
	}
	return strings.Join(ids, ", ")
}

func (r *initRun) warn(format string, a ...any) { r.warns = append(r.warns, fmt.Sprintf(format, a...)) }

func (r *initRun) mkdir(path string, perm os.FileMode, uid, gid int) {
	if _, err := os.Stat(path); err == nil {
		fmt.Fprintf(r.out, "kept     %s\n", path)
		return
	}
	if err := os.MkdirAll(path, perm); err != nil {
		r.warn("cannot create %s: %v", path, err)
		return
	}
	r.own(path, uid, gid)
	fmt.Fprintf(r.out, "created  %s\n", path)
}

// file writes a new file and leaves an existing one alone.
func (r *initRun) file(path, content string, perm os.FileMode, uid, gid int) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm) // #nosec G304 G302 -- under the folder the operator named; the files are read by the containers
	if errors.Is(err, fs.ErrExist) {
		fmt.Fprintf(r.out, "kept     %s (already there, not changed)\n", path)
		return
	}
	if err != nil {
		r.warn("cannot create %s: %v", path, err)
		return
	}
	_, err = io.WriteString(f, content)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		r.warn("cannot write %s: %v", path, err)
		return
	}
	r.own(path, uid, gid)
	fmt.Fprintf(r.out, "created  %s\n", path)
}

func (r *initRun) own(path string, uid, gid int) {
	if err := r.chown(path, uid, gid); err != nil {
		r.warn("cannot give %s to uid %d:%d (%v): run it as root (--user 0), or: sudo chown %d:%d %s", path, uid, gid, err, uid, gid, path)
	}
}

// replaceOnce swaps old for new, which must appear exactly once: a template that changed shape fails loudly.
func replaceOnce(s, old, repl string) (string, error) {
	if n := strings.Count(s, old); n != 1 {
		return "", fmt.Errorf("expected %q once, found it %d times", old, n)
	}
	return strings.Replace(s, old, repl, 1), nil
}

// setEnvLine sets KEY=value on the one line that starts with KEY=.
func setEnvLine(s, key, value string) (string, error) {
	lines := strings.Split(s, "\n")
	hit := 0
	for i, l := range lines {
		if strings.HasPrefix(l, key+"=") {
			lines[i] = key + "=" + value
			hit++
		}
	}
	if hit != 1 {
		return "", fmt.Errorf("expected one %s= line, found %d", key, hit)
	}
	return strings.Join(lines, "\n"), nil
}
