package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"strings"

	"github.com/macleodtech/crowsnest/internal/dockerguard"
)

const policyUsage = `usage: crowsnest policy allow-exception --file policy.yaml --name NAME --image IMAGE [flags]

Adds one exception to policy.yaml: the host-side way to let one container do what the policy never grants by
itself (a LAN address, a pinned address, a relaxed security profile). The dashboard shows the exact command, with your
values filled in, when a game needs one. Run it on the host; the dashboard cannot, on purpose. The guard picks the
change up within seconds, with no restart.

  --file FILE        the policy file
  --name NAME        the exact container name the exception is for
  --image IMAGE      the one image it may run, without a tag
  --network N=IP     an extra network it may join, with the one address it may be pinned to (repeat; "N=" or "N" with no
                     address means an automatic one)
  --secopt OPT       a security option it may ask for, such as seccomp=unconfined (repeat)

It refuses a name that already has an exception, and leaves the file untouched if the result would not load. From the
released image, with the policy folder mounted:

  docker run --rm --user 0 -v /path/to/policy:/p ghcr.io/macleodtech/crowsnest:latest \
    policy allow-exception --file /p/policy.yaml --name windrose --image ...`

var (
	exNameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	exImageRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:-]{0,255}$`)
	exNetRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	exSecOptRe = regexp.MustCompile(`^[a-z][a-z0-9_.:=/-]{0,127}$`)
	exTopRe    = regexp.MustCompile(`(?m)^exceptions:[ \t]*(\[\s*\])?[ \t]*(#.*)?$`)
)

type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

func runPolicy(args []string, out io.Writer) error {
	if len(args) == 0 || args[0] != "allow-exception" {
		return errors.New(policyUsage)
	}
	fs := flag.NewFlagSet("policy allow-exception", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var file, name, image string
	var nets, secopts listFlag
	fs.StringVar(&file, "file", "", "")
	fs.StringVar(&name, "name", "", "")
	fs.StringVar(&image, "image", "", "")
	fs.Var(&nets, "network", "")
	fs.Var(&secopts, "secopt", "")
	if err := fs.Parse(args[1:]); err != nil {
		return fmt.Errorf("%w\n\n%s", err, policyUsage)
	}
	if file == "" || name == "" || image == "" {
		return fmt.Errorf("--file, --name and --image are required\n\n%s", policyUsage)
	}
	entry, err := exceptionYAML(name, image, nets, secopts)
	if err != nil {
		return err
	}
	old, err := os.ReadFile(file) // #nosec G304 -- operator-supplied path
	if err != nil {
		return err
	}
	cur, err := dockerguard.ParsePolicy(old)
	if err != nil {
		return fmt.Errorf("%s does not load as it is, so nothing was changed: %w", file, err)
	}
	for _, e := range cur.Exceptions {
		if e.Name == name {
			return fmt.Errorf("%s already has an exception for %q; edit it by hand if it should change", file, name)
		}
	}
	next := insertException(string(old), entry)
	if _, err := dockerguard.ParsePolicy([]byte(next)); err != nil {
		return fmt.Errorf("the result would not load, so nothing was changed: %w", err)
	}
	// Written in place so the file keeps its owner and mode.
	if err := os.WriteFile(file, []byte(next), 0o600); err != nil { // #nosec G703 G306 -- the operator named this file on their own command line; it exists, so its mode is kept
		return err
	}
	fmt.Fprintf(out, "Added an exception for %s to %s. The guard applies it within a few seconds.\n", name, file)
	return nil
}

// exceptionYAML is one list entry, validated: every value ends up in YAML as it is typed here.
func exceptionYAML(name, image string, nets, secopts []string) (string, error) {
	if !exNameRe.MatchString(name) {
		return "", fmt.Errorf("--name %q is not a container name", name)
	}
	if !exImageRe.MatchString(image) {
		return "", fmt.Errorf("--image %q is not an image repository", image)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  - name: %s\n    image: %s\n", name, image)
	if len(nets) > 0 {
		b.WriteString("    networks:\n")
		for _, n := range nets {
			nn, ip, _ := strings.Cut(n, "=")
			if !exNetRe.MatchString(nn) {
				return "", fmt.Errorf("--network %q: the network name is not valid", n)
			}
			if ip == "" {
				fmt.Fprintf(&b, "      %s: []\n", nn)
				continue
			}
			if net.ParseIP(ip) == nil {
				return "", fmt.Errorf("--network %q: %q is not an IP address", n, ip)
			}
			fmt.Fprintf(&b, "      %s: [%s]\n", nn, ip)
		}
	}
	if len(secopts) > 0 {
		for _, s := range secopts {
			if !exSecOptRe.MatchString(s) {
				return "", fmt.Errorf("--secopt %q is not a security option", s)
			}
		}
		fmt.Fprintf(&b, "    secopts: [%s]\n", strings.Join(secopts, ", "))
	}
	return b.String(), nil
}

// insertException puts a list entry under the policy's top-level exceptions: key, or adds the key at the end.
func insertException(doc, entry string) string {
	if loc := exTopRe.FindStringIndex(doc); loc != nil {
		line := doc[loc[0]:loc[1]]
		if strings.Contains(line, "[") { // "exceptions: []" becomes a block list
			return doc[:loc[0]] + "exceptions:\n" + entry + doc[loc[1]:]
		}
		nl := strings.IndexByte(doc[loc[1]:], '\n')
		if nl < 0 {
			return doc + "\n" + entry
		}
		at := loc[1] + nl + 1
		return doc[:at] + entry + doc[at:]
	}
	if doc != "" && !strings.HasSuffix(doc, "\n") {
		doc += "\n"
	}
	return doc + "\n# Added by `crowsnest policy allow-exception`: one container may do what the policy otherwise never grants.\nexceptions:\n" + entry
}
