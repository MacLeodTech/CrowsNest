// Command crowsnest is a self-hosted controller for game server Docker
// containers: start/stop, live logs, status, and an exclusivity guard that
// keeps at most one game server running at a time.
package main

import (
	"bufio"
	"context"
	"fmt"
	"github.com/macleodtech/crowsnest/internal/gamefiles"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/macleodtech/crowsnest/internal/audit"
	"github.com/macleodtech/crowsnest/internal/auth"
	"github.com/macleodtech/crowsnest/internal/backup"
	"github.com/macleodtech/crowsnest/internal/config"
	"github.com/macleodtech/crowsnest/internal/crashwatch"
	"github.com/macleodtech/crowsnest/internal/dockerctl"
	"github.com/macleodtech/crowsnest/internal/exclusivity"
	"github.com/macleodtech/crowsnest/internal/games"
	"github.com/macleodtech/crowsnest/internal/history"
	"github.com/macleodtech/crowsnest/internal/idleshutdown"
	"github.com/macleodtech/crowsnest/internal/imagecheck"
	"github.com/macleodtech/crowsnest/internal/logging"
	"github.com/macleodtech/crowsnest/internal/managed"
	"github.com/macleodtech/crowsnest/internal/mfa"
	"github.com/macleodtech/crowsnest/internal/modules"
	"github.com/macleodtech/crowsnest/internal/nightshutdown"
	"github.com/macleodtech/crowsnest/internal/notify"
	"github.com/macleodtech/crowsnest/internal/playerwatch"
	"github.com/macleodtech/crowsnest/internal/restore"
	"github.com/macleodtech/crowsnest/internal/schedule"
	"github.com/macleodtech/crowsnest/internal/settings"
	"github.com/macleodtech/crowsnest/internal/statehub"
	"github.com/macleodtech/crowsnest/internal/vault"
	"github.com/macleodtech/crowsnest/internal/web"
)

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "set-password", "clear-password", "set-role", "set-games", "set-start-only", "revoke-sessions", "enable-password-login", "doctor":
		prepareUsersVault()
	}

	switch cmd {
	case "version", "--version", "-v":
		fmt.Println("crowsnest " + versionString())
	case "serve":
		if err := serve(); err != nil {
			log.Fatal(err)
		}
	case "execguard":
		if err := runExecGuard(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "guard":
		if err := runGuard(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	case "render":
		if err := runRender(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	case "module":
		if len(os.Args) >= 3 && os.Args[2] == "check" {
			os.Exit(runModuleCheck(os.Args[3:], os.Stdout))
		}
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, moduleUsage)
			os.Exit(2)
		}
		if os.Args[2] == "keygen" || os.Args[2] == "sign" { // publisher commands: no config needed
			os.Exit((&moduleTool{in: os.Stdin, out: os.Stdout}).run(os.Args[2:]))
		}
		cfg, err := config.Load(configPath())
		if err != nil {
			fmt.Fprintln(os.Stderr, "FAIL  config does not load:", err)
			os.Exit(1)
		}
		var tk []modules.TrustedKey
		for _, k := range cfg.Managed.TrustedKeys {
			tk = append(tk, modules.TrustedKey{Name: k.Name, Key: k.PublicKey})
		}
		keys, err := modules.ParseTrustedKeys(tk)
		if err != nil {
			fmt.Fprintln(os.Stderr, "FAIL  managed.trusted_keys:", err)
			os.Exit(1)
		}
		t := &moduleTool{dir: cfg.ModulesDir, keys: keys, in: os.Stdin, out: os.Stdout}
		os.Exit(t.run(os.Args[2:]))
	case "rekey":
		if len(os.Args) != 2 {
			fmt.Fprintln(os.Stderr, errRekeyUsage)
			os.Exit(2)
		}
		if err := runRekey(os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	case "audit":
		if err := runAudit(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	case "state":
		if err := runState(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	case "policy":
		if err := runPolicy(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	case "init":
		if err := runInit(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	case "doctor":
		cfg, err := config.Load(configPath())
		if err != nil {
			fmt.Fprintln(os.Stderr, "FAIL  config does not load:", err)
			os.Exit(1)
		}
		os.Exit(runDoctor(cfg, &dockerctl.Client{Host: cfg.Server.DockerHost}, os.Stdout))
	case "healthcheck":
		if len(os.Args) > 2 { // `healthcheck URL`: a guard-only image has no wget to probe the guard's /_ping
			os.Exit(probeArg(os.Args[2]))
		}
		os.Exit(healthcheck())
	case "set-password":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: crowsnest set-password <username>")
			os.Exit(2)
		}
		if err := setPassword(os.Args[2]); err != nil {
			log.Fatal(err)
		}
	case "clear-password":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: crowsnest clear-password <username>")
			os.Exit(2)
		}
		if err := clearPassword(os.Args[2]); err != nil {
			log.Fatal(err)
		}
	case "revoke-sessions":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: crowsnest revoke-sessions <username>")
			os.Exit(2)
		}
		if err := revokeSessions(os.Args[2]); err != nil {
			log.Fatal(err)
		}
	case "set-role":
		if len(os.Args) < 4 {
			fmt.Fprintln(os.Stderr, "usage: crowsnest set-role <username> <admin|player>")
			os.Exit(2)
		}
		if err := setRole(os.Args[2], os.Args[3]); err != nil {
			log.Fatal(err)
		}
	case "set-games":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: crowsnest set-games <username> [game-id,game-id,...]  (no list: allow every game)")
			os.Exit(2)
		}
		list := ""
		if len(os.Args) > 3 {
			list = os.Args[3]
		}
		if err := setGames(os.Args[2], list); err != nil {
			log.Fatal(err)
		}
	case "set-start-only":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: crowsnest set-start-only <username> [game-id,game-id,...]  (no list: lift the limit)")
			os.Exit(2)
		}
		list := ""
		if len(os.Args) > 3 {
			list = os.Args[3]
		}
		if err := setStartOnly(os.Args[2], list); err != nil {
			log.Fatal(err)
		}
	case "enable-password-login":
		if err := enablePasswordLogin(); err != nil {
			log.Fatal(err)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q (want: serve, init, policy, doctor, module, execguard, guard, healthcheck, set-password, set-role, set-games, set-start-only, revoke-sessions, enable-password-login)\n", cmd)
		os.Exit(2)
	}
}

// newMux builds the HTTP route table: the always-present healthcheck plus,
// when app is non-nil, the game-control API. app is nil only in the
// healthz-only test case; serve() always supplies one.
func newMux(app *web.App) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	if app != nil {
		app.Routes(mux)
	}
	return mux
}

// configPath returns the config.yaml location: $CROWSNEST_CONFIG if set,
// else the container runtime default under /app (see Dockerfile WORKDIR).
func configPath() string {
	if p := os.Getenv("CROWSNEST_CONFIG"); p != "" {
		return p
	}
	return "/app/config.yaml"
}

func serve() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load(configPath())
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if err := logging.Setup(os.Stderr, cfg.Server.LogLevel, cfg.Server.LogFormat); err != nil {
		return fmt.Errorf("server.log_level / server.log_format: %w", err)
	}
	auditLog, err := audit.Open(cfg.Server.AuditFile)
	if err != nil {
		return err
	}
	defer auditLog.Close()
	audit.Default = auditLog

	docker := &dockerctl.Client{Host: cfg.Server.DockerHost}
	mods, err := modules.ForConfig(cfg, log.Printf)
	if err != nil {
		return fmt.Errorf("load modules: %w", err)
	}
	defs, runners := mods.Build(cfg, docker)
	registry, err := games.NewRegistry(defs)
	if err != nil {
		return fmt.Errorf("build game registry: %w", err)
	}
	for _, d := range defs {
		if !games.CanCountPlayers(d) {
			log.Printf("warning: %s has no player counter configured — idle and night shutdown will never stop it", d.ID)
		}
	}
	for _, r := range runners {
		go r.Run(ctx)
	}

	vlt, err := vault.New(os.Getenv(vault.EnvKey), filepath.Join(filepath.Dir(cfg.Server.SessionSecretFile), "master.key"))
	if err != nil {
		return err
	}
	if vlt.Source == vault.SourceFile {
		log.Printf("warning: secrets on disk are encrypted with a key kept in %s, next to the data; set %s (from outside the data volume) so a copy of the volume alone can't open them",
			filepath.Join(filepath.Dir(cfg.Server.SessionSecretFile), "master.key"), vault.EnvKey)
	}

	auth.SetUsersVault(vlt)
	if sealed, err := auth.SealUsersFile(cfg.UsersFile); err != nil {
		return fmt.Errorf("encrypt users file: %w", err)
	} else if sealed {
		log.Printf("users file %s is now encrypted", cfg.UsersFile)
	}
	userStore, err := auth.NewUserStore(cfg.UsersFile)
	if err != nil {
		return fmt.Errorf("load users: %w", err)
	}
	go userStore.Watch(ctx, 3*time.Second)
	setup := &auth.Setup{Store: userStore, CodeFile: filepath.Join(filepath.Dir(cfg.Server.SessionSecretFile), "setup-token")}
	if users := userStore.Snapshot(); len(users) == 0 {
		if code, _, err := setup.Code(); err != nil {
			log.Printf("warning: no users configured yet in %s and no setup code could be made (%v) — run `crowsnest set-password <username>` to create one", cfg.UsersFile, err)
		} else {
			log.Printf("setup: no users yet. Open /setup in a browser and enter the setup code %s (also saved in %s), or run `crowsnest set-password <username>`", code, setup.CodeFile)
		}
	} else if !hasAdmin(users) {
		log.Printf("warning: no admin in %s; a Google-only user with no role is a player — run `crowsnest set-role <username> admin`", cfg.UsersFile)
	}
	importLegacyGoogleUsers(cfg, userStore)
	secret, err := auth.LoadOrCreateSealedSecret(cfg.Server.SessionSecretFile, vlt)
	if err != nil {
		return fmt.Errorf("load session secret: %w", err)
	}
	trustedProxies, err := auth.ParseTrustedProxies(cfg.Server.TrustedProxies)
	if err != nil {
		return fmt.Errorf("parse trusted proxies: %w", err)
	}
	loginLimiter := auth.NewLimiter(10, 5*time.Minute)
	go loginLimiter.RunPruner(ctx, 10*time.Minute)
	userLimiter := auth.NewLimiter(10, 15*time.Minute) // failed sign-ins per username, from any address
	go userLimiter.RunPruner(ctx, 10*time.Minute)
	auth.UseSecureCookieName(cfg.Server.SecureCookies)
	sessions := auth.NewSessionManager(secret, time.Duration(cfg.Server.SessionIdleMinutes)*time.Minute)
	sessions.AbsoluteMax = time.Duration(cfg.Server.SessionMaxHours) * time.Hour
	sessions.Secure = cfg.Server.SecureCookies
	sessions.Store = userStore // per-user revocation; follows `revoke-sessions` live
	authSvc := &auth.Service{
		Store:                userStore,
		Sessions:             sessions,
		LoginLimiter:         loginLimiter,
		UserLimiter:          userLimiter,
		TrustedProxies:       trustedProxies,
		SecureCookies:        cfg.Server.SecureCookies,
		DisablePasswordLogin: !cfg.Auth.PasswordLoginEnabled(),
	}
	authSvc.LoadKnownAddrs(filepath.Join(filepath.Dir(cfg.Server.SettingsFile), "known-addrs.json"))
	envGoogle, err := googleLogin(cfg)
	if err != nil {
		return err
	}
	// The login object always exists, so the dashboard can switch Google on
	// or off while the server runs; the routes answer 404 while it is off.
	google := &auth.GoogleLogin{Store: userStore}
	fallback := auth.GoogleSettings{}
	if envGoogle != nil {
		fallback = auth.GoogleSettings{Enabled: true, ClientID: envGoogle.ClientID, ClientSecret: envGoogle.ClientSecret, RedirectURL: envGoogle.RedirectURL}
	}
	googleConf, err := auth.NewGoogleConfStore(
		filepath.Join(filepath.Dir(cfg.Server.SettingsFile), "auth.json"),
		vlt, fallback)
	if err != nil {
		log.Printf("warning: dashboard Google sign-in settings ignored: %v", err)
	}
	if googleConf == nil {
		return fmt.Errorf("google sign-in settings: %w", err)
	}
	googleConf.Apply(google)
	google.EdgeAudience = strings.TrimSpace(os.Getenv("CROWSNEST_EDGE_AUDIENCE")) // Edge SSO: oauth2-proxy's Google client id
	google.AutoEdge = os.Getenv("CROWSNEST_AUTO_EDGE") == "true"                  // /login passes a signed-in browser straight through
	authPrefs, err := auth.NewPrefsStore(filepath.Join(filepath.Dir(cfg.Server.SettingsFile), "auth-prefs.json"))
	if err != nil {
		return err
	}
	authSvc.SetPasswordLoginOverride(authPrefs.PasswordLogin())
	mfaStore, err := mfa.NewStore(filepath.Join(filepath.Dir(cfg.Server.SettingsFile), "mfa.json"), vlt)
	if err != nil {
		return err
	}
	authSvc.MFA = mfaStore
	if pk := cfg.Auth.Passkeys; pk != nil {
		pkStore, err := auth.NewPasskeyStore(filepath.Join(filepath.Dir(cfg.Server.SettingsFile), "passkeys.json"))
		if err != nil {
			return err
		}
		if authSvc.Passkeys, err = auth.NewPasskeys(pkStore, pk.RPID, pk.Origins); err != nil {
			return fmt.Errorf("auth.passkeys: %w", err)
		}
	}
	stateDir := filepath.Dir(cfg.Server.SettingsFile)
	sessionStore, err := auth.NewSessionStore(filepath.Join(stateDir, "sessions.json"))
	if err != nil {
		return err
	}
	sessions.Registry = sessionStore // per-device sign-out; sessions made before this existed are ended once
	profiles, err := auth.NewProfileStore(filepath.Join(stateDir, "profiles.json"))
	if err != nil {
		return err
	}
	oidcStore, err := auth.NewOIDCStore(filepath.Join(filepath.Dir(cfg.Server.SettingsFile), "oidc.json"), vlt)
	if err != nil {
		log.Printf("warning: %v", err)
	}
	if oidcStore == nil {
		return fmt.Errorf("sign-in providers: %w", err)
	}
	oidcLogin := &auth.OIDCLogin{Store: oidcStore, Google: google, Users: userStore, Service: authSvc}
	if _, src := googleConf.Effective(); google.Active() {
		pwState := "enabled" // a word, not a credential
		if authSvc.PasswordLoginDisabled() {
			pwState = "disabled"
		}
		log.Printf("auth: Google sign-in enabled (settings from %s); password sign-in %s", src, pwState)
	}
	sessions.Allowed = sessionAllowed(userStore.Snapshot, google, oidcLogin, authSvc.PasswordLoginDisabled)

	templates, err := web.LoadTemplates()
	if err != nil {
		return fmt.Errorf("load templates: %w", err)
	}

	settingsStore, err := settings.New(settings.Values{
		IdleEnabled:    cfg.IdleShutdown.Enabled,
		IdleMinutes:    cfg.IdleShutdown.IdleMinutes,
		NightEnabled:   cfg.NightShutdown.Enabled,
		NightStartHour: cfg.NightShutdown.StartHour,
		NightEndHour:   cfg.NightShutdown.EndHour,
		MaxActiveGames: cfg.Server.MaxActiveGames,
	}, cfg.Server.SettingsFile)
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}
	log.Printf("settings: %+v (changes saved to %s)", settingsStore.Get(), cfg.Server.SettingsFile)

	activity, err := history.Open(cfg.Server.HistoryFile, time.Duration(cfg.Server.HistoryRetentionDays)*24*time.Hour)
	if err != nil {
		return fmt.Errorf("open activity log: %w", err)
	}
	go activity.RunPruner(ctx)
	if err := activity.LoadHidden(filepath.Join(filepath.Dir(cfg.Server.SettingsFile), "hidden-players.json")); err != nil {
		return fmt.Errorf("load hidden players: %w", err)
	}

	var backupRoot *backup.Root
	if cfg.Platform.BackupsRoot != "" {
		mode, _ := cfg.Platform.DirMode() // validated when the config loads
		backupRoot = &backup.Root{
			Mount: cfg.Platform.BackupsMount, Mode: mode,
			StateFile:  filepath.Join(filepath.Dir(cfg.Server.SettingsFile), "backups-root"),
			ConfirmNew: cfg.Platform.BackupsConfirmNew,
		}
		if err := backupRoot.Verify(); err != nil {
			log.Printf("warning: %v (backups to the shared folder are refused until this is fixed)", err)
		}
	}
	exclusivityMgr := exclusivity.NewManager(registry, docker)
	exclusivityMgr.History = activity
	backups := &backup.Manager{Docker: docker, Root: backupRoot, History: activity, BaseContext: ctx, OffsiteFile: cfg.Platform.OffsiteStatusFile}
	exclusivityMgr.Backups = backups
	gameFiles := &gamefiles.Service{Docker: docker, HistoryDir: filepath.Join(filepath.Dir(cfg.Server.SettingsFile), "file-history"), Vault: vlt}
	exclusivityMgr.MaxActiveFunc = func() int { return settingsStore.Get().MaxActiveGames }
	exclusivityMgr.CooldownFunc = func(id string) (time.Duration, bool) {
		secs, ok := settingsStore.Get().CooldownOverride(id)
		return time.Duration(secs) * time.Second, ok
	}
	if budget := newMemoryBudget(cfg, registry); budget != nil {
		exclusivityMgr.Memory = budget
		go sampleMemory(ctx, budget, docker, registry)
	}
	// Background starts (compose pull/up) belong to the process, not to the
	// HTTP request that asked for them; shutdown cancels them.
	exclusivityMgr.BaseContext = ctx

	// One observer per game feeds the dashboard, its live stream, player
	// announcements and both auto-stop loops. Every start/stop transition
	// pokes it, so the change shows at once.
	hub := statehub.New(registry)
	hub.Busy = func(id string) bool { return exclusivityMgr.Starting(id) || exclusivityMgr.Stopping(id) }
	exclusivityMgr.OnChange = func(id string) { hub.Poke(id); hub.Signal() }
	go hub.Run(ctx)

	var metricsToken string
	if env := cfg.Server.MetricsTokenEnv; env != "" {
		if metricsToken = os.Getenv(env); metricsToken == "" {
			log.Printf("warning: server.metrics_token_env names %s, which is not set: /metrics stays off", env)
		}
	}

	metricsLimiter := auth.NewLimiter(10, 5*time.Minute) // wrong bearer tokens per address
	go metricsLimiter.RunPruner(ctx, 10*time.Minute)
	app := &web.App{
		MetricsToken:   metricsToken,
		MetricsLimiter: metricsLimiter,
		Hub:            hub,
		Registry:       registry,
		Docker:         docker,
		Exclusivity:    exclusivityMgr,
		Auth:           authSvc,
		Setup:          setup,
		Google:         google,
		GoogleConf:     googleConf,
		AuthPrefs:      authPrefs,
		MFA:            mfaStore,
		Profiles:       profiles,
		OIDC:           oidcLogin,
		Settings:       settingsStore,
		TimeZone:       cfg.Server.TZ,
		History:        activity,
		HostPaths:      cfg.Server.HostDiskPaths,
		Backups:        backups,
		Files:          gameFiles,
		Templates:      templates,
	}
	authSvc.OnSignIn = app.NoteSignIn

	var managedMgr *managed.Manager
	if cfg.Managed.Dir != "" {
		if cfg.Managed.PolicyEditable {
			log.Printf("warning: managed.policy_editable is on: the panel can rewrite %s (it may only tighten it, but it can still remove limits it was given)", cfg.Managed.PolicyFile)
		}
		mgr := &managed.Manager{
			Vault:   vlt,
			Backups: backupRoot,
			Dir:     cfg.Managed.Dir, ModulesDir: cfg.ModulesDir, PolicyFile: cfg.Managed.PolicyFile, PolicyEditable: cfg.Managed.PolicyEditable, Platform: modules.PlatformFrom(cfg.Platform),
			Modules: mods, Config: cfg, Docker: docker, Wire: docker, Registry: registry,
			Busy: func(id string) bool { return exclusivityMgr.Starting(id) || exclusivityMgr.Stopping(id) },
		}
		if err := mgr.Restore(ctx); err != nil {
			return fmt.Errorf("managed games: %w", err)
		}
		mgr.RunHelper = func(ctx context.Context, spec dockerctl.CreateSpec) error {
			return docker.RunOnce(ctx, spec, 10*time.Minute, time.Second)
		}
		mgr.RunHelperOutput = func(ctx context.Context, spec dockerctl.CreateSpec, maxOut int64) (string, error) {
			return docker.RunOnceOutput(ctx, spec, 2*time.Minute, 500*time.Millisecond, maxOut)
		}
		gameFiles.Helper = mgr
		app.Managed = mgr
		managedMgr = mgr
		var tk []modules.TrustedKey
		for _, k := range cfg.Managed.TrustedKeys {
			tk = append(tk, modules.TrustedKey{Name: k.Name, Key: k.PublicKey})
		}
		if app.TrustedKeys, err = modules.ParseTrustedKeys(tk); err != nil {
			return fmt.Errorf("managed.trusted_keys: %w", err)
		}
		app.Modules, app.ModulesDir = mods, cfg.ModulesDir
		app.CatalogueURL = cfg.Managed.CatalogueURL
		if uc := cfg.Managed.UpdateCheck; uc != "off" {
			mgr.Resolver = &imagecheck.Client{}
			go mgr.RunUpdateChecks(ctx, uc)
		}
		log.Printf("managed games: enabled from the dashboard, state in %s, policy %s", cfg.Managed.Dir, cfg.Managed.PolicyFile)
	}

	notifyStatus := &notify.Status{}
	mentions, err := notify.OpenMentions(filepath.Join(filepath.Dir(cfg.Server.SettingsFile), "mentions.json"))
	if err != nil {
		return err
	}
	app.Mentions = mentions
	channels, notifier := buildNotifier(*cfg.Notifications, notifyStatus, mentions)
	for _, c := range channels {
		app.DiscordOn = app.DiscordOn || c == "discord"
	}
	app.AuditFile = auditLog.Path()
	app.Notify = notifyStatus
	app.Notifier = notifier
	app.NotifyConfigured = len(channels) > 0
	if len(channels) > 0 {
		// The panel can rewrite its own audit file; a hash posted where it cannot reach cannot be rewritten.
		kick := make(chan struct{}, 1)
		if activity != nil {
			// who may sign in, and the panel's own settings, are what an intruder most wants to erase
			activity.OnRecord = func(kind string) {
				if kind == history.KindUsers || kind == history.KindSettings {
					select {
					case kick <- struct{}{}:
					default:
					}
				}
			}
		}
		go audit.RunAnchors(ctx, auditLog, 24*time.Hour, audit.AnchorSoon, kick, func(msg string) { notifier.Notify(ctx, msg) })
	}
	if len(channels) == 0 && cfg.Notifications.DiscordWebhookURLEnv != "" {
		log.Printf("notify: %s is not set — Discord notifications disabled", cfg.Notifications.DiscordWebhookURLEnv)
	}

	// Manual starts/stops/switches and failed starts notify too. Auto-stops
	// call Stop without an actor, so they don't double up with idle/night's
	// own messages.
	exclusivityMgr.Notifier = notifier
	backups.Notifier = notifier
	if managedMgr != nil && backupRoot != nil {
		app.Restore = &restore.Manager{
			Docker: docker, Control: exclusivityMgr, Backups: backups, Spec: managedMgr.RestoreSpec,
			History: activity, Notifier: notifier, BaseContext: ctx,
		}
	}
	// Re-check the shared backups folder every minute: a drive that disappears
	// or fills is announced once, and backups are refused until it is back.
	go backups.RunMonitor(ctx, time.Minute, registry.All)

	crashes := crashwatch.New(registry, docker)
	crashes.Crashes = cfg.CrashLoop.Crashes
	crashes.Window = time.Duration(cfg.CrashLoop.WindowMinutes) * time.Minute
	crashes.History = activity
	crashes.Notifier = notifier
	app.Crashes = crashes
	if cfg.CrashLoop.Enabled == nil || *cfg.CrashLoop.Enabled {
		go crashes.Run(ctx)
	}

	// Both auto-stop loops always run and re-read the settings store each
	// tick, so toggling or retuning them from the dashboard applies at once.
	idle := idleshutdown.New(
		registry,
		exclusivityMgr,
		time.Duration(settingsStore.Get().IdleMinutes)*time.Minute,
		time.Duration(cfg.IdleShutdown.CheckIntervalSeconds)*time.Second,
	)
	idle.Settings = func() (bool, time.Duration) {
		v := settingsStore.Get()
		return v.IdleEnabled, time.Duration(v.IdleMinutes) * time.Minute
	}
	idle.GameIdle = func(id string) (time.Duration, bool) {
		v := settingsStore.Get()
		if g, ok := v.PerGame[id]; ok && g.IdleMinutes != nil {
			return time.Duration(*g.IdleMinutes) * time.Minute, true
		}
		return 0, false
	}
	idle.Notifier = notifier
	idle.History = activity
	idle.Hub = hub
	app.IdleTimer = idle
	go idle.Run(ctx)

	loc, err := cfg.Server.Location()
	if err != nil {
		return fmt.Errorf("night shutdown: %w", err)
	}
	night := nightshutdown.New(
		registry,
		exclusivityMgr,
		settingsStore.Get().NightStartHour,
		settingsStore.Get().NightEndHour,
		time.Duration(cfg.NightShutdown.CheckIntervalMinutes)*time.Minute,
		loc,
	)
	night.Settings = func() (bool, int, int) {
		v := settingsStore.Get()
		return v.NightEnabled, v.NightStartHour, v.NightEndHour
	}
	night.GameOverride = func(id string) (bool, bool) { return settingsStore.Get().NightOverride(id) }
	night.Notifier = notifier
	night.History = activity
	night.Hub = hub
	night.StartedAt = docker.StartedAt
	night.MinUptime = time.Duration(cfg.NightShutdown.MinUptimeMinutes) * time.Minute
	go night.Run(ctx)

	schedStore, err := schedule.Open(filepath.Join(filepath.Dir(cfg.Server.SettingsFile), "schedules.json"))
	if err != nil {
		return err
	}
	app.Schedules = schedStore
	sched := &schedule.Runner{
		Store: schedStore, Registry: registry, Control: exclusivityMgr, Backups: backups, Hub: hub, History: activity, Loc: loc,
		ActorCtx: exclusivity.WithActor,
		Notify:   func(ctx context.Context, msg string) { notifier.Notify(ctx, msg) },
	}
	go sched.Run(ctx)

	// Always runs: it feeds the activity log's playtime totals, and only posts
	// join/leave messages when a webhook is set and player_events isn't off.
	var joinLeave playerwatch.Notifier
	if len(channels) > 0 && cfg.Notifications.PlayerEventsEnabled() {
		joinLeave = notifier
	}
	watcher := playerwatch.New(registry, joinLeave, 30*time.Second)
	if len(channels) > 0 && cfg.Notifications.ReadyNoticesEnabled() {
		watcher.Ready = notifier
	}
	watcher.History = activity
	watcher.Hub = hub // re-checks on every hub change
	go watcher.Run(ctx)

	// Header/idle timeouts bound slow or idle clients (slowloris). No
	// Read/WriteTimeout: the log and startup-progress SSE streams stay open
	// for as long as the dashboard is watching.
	srv := &http.Server{
		Addr:              cfg.Server.Addr,
		Handler:           auth.SecurityHeaders(cfg.Server.SecureCookies, bodyDeadlines(app.MFAGate(newMux(app)))),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}

	serveErr := make(chan error, 1)
	go func() {
		log.Printf("crowsnest %s listening on %s", versionString(), cfg.Server.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	stop()
	log.Printf("shutting down (signal received)")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	// Let cancelled background starts unwind (and report) before exiting. A
	// stop already under way is not interrupted: it runs on the docker
	// daemon, and the process only waits briefly for it.
	waited := make(chan struct{})
	go func() { exclusivityMgr.Wait(); backups.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(10 * time.Second):
		log.Printf("shutdown: background operations still running; exiting anyway")
	}
	return <-serveErr
}

// setPassword implements `crowsnest set-password <username>`: reads a
// password from stdin (not hidden — pipe it in, e.g. from a password
// manager, rather than typing it where it might echo to the terminal) and
// upserts its bcrypt hash into the configured users file.
func setPassword(username string) error {
	cfg, err := config.Load(configPath())
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	fmt.Fprintf(os.Stderr, "Password for %s: ", username)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && err != io.EOF {
		return fmt.Errorf("read password: %w", err)
	}
	password := strings.TrimRight(line, "\r\n")
	if password == "" {
		return fmt.Errorf("password must not be empty")
	}

	hash, err := auth.HashPassword(password)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	if err := auth.SetUserHash(cfg.UsersFile, username, hash); err != nil {
		return err
	}
	fmt.Printf("Password set for %s in %s\n", strings.ToLower(username), cfg.UsersFile)
	return nil
}

// clearPassword implements `crowsnest clear-password <username>`: drops the stored
// password hash of a user who signs in with Google, so a leaked users file or an
// old password can't be used. It refuses unless Google sign-in is set up for them.
// Existing sessions are revoked too, since they were issued on the password.
func clearPassword(username string) error {
	cfg, err := config.Load(configPath())
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	other := cfg.Auth.Google != nil
	if other {
		users, err := auth.LoadUsers(cfg.UsersFile)
		if err != nil {
			return err
		}
		other = users[strings.ToLower(username)].GoogleEmail != ""
	}
	if err := auth.ClearPasswordHash(cfg.UsersFile, username, other); err != nil {
		return err
	}
	if err := auth.RevokeSessions(cfg.UsersFile, username, true); err != nil {
		return err
	}
	fmt.Printf("Cleared the password for %s; they sign in with Google now (role kept, sessions revoked)\n", strings.ToLower(username))
	return nil
}

// revokeSessions implements `crowsnest revoke-sessions <username>`: marks
// every session currently issued for username invalid, forcing a fresh
// login on every device — e.g. after a lost/compromised device, or when
// offboarding a user. Like set-password, this edits the users file but
// is picked up by a running server within a few seconds.
func revokeSessions(username string) error {
	cfg, err := config.Load(configPath())
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if err := auth.RevokeSessions(cfg.UsersFile, username, false); err != nil {
		return err
	}
	fmt.Printf("Revoked sessions for %s in %s — a running server picks this up within a few seconds\n", strings.ToLower(username), cfg.UsersFile)
	return nil
}

// enablePasswordLogin is the way back in when password sign-in was turned off
// from the dashboard and the other sign-in method stopped working. It saves
// "password sign-in on" where the dashboard keeps its choice, which wins over
// config.yaml; restart the server for it to apply.
func enablePasswordLogin() error {
	cfg, err := config.Load(configPath())
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	store, err := auth.NewPrefsStore(filepath.Join(filepath.Dir(cfg.Server.SettingsFile), "auth-prefs.json"))
	if err != nil {
		return err
	}
	on := true
	if err := store.SetPasswordLogin(&on); err != nil {
		return err
	}
	fmt.Println("Password sign-in is on again. Restart CrowsNest for it to apply.")
	return nil
}

// setRole implements `crowsnest set-role <username> <admin|player>`. Admins
// can change settings; players can start, stop and switch games. A running
// server picks the change up within a few seconds.
func setRole(username, roleName string) error {
	role, err := auth.ParseRole(roleName)
	if err != nil {
		return err
	}
	cfg, err := config.Load(configPath())
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if err := auth.SetRole(cfg.UsersFile, username, role, false); err != nil {
		return err
	}
	fmt.Printf("%s is now %s (a running server picks this up within a few seconds)\n", strings.ToLower(username), role)
	return nil
}

// prepareUsersVault lets a command that reads or writes the users file open it when it is encrypted. The key
// is CROWSNEST_MASTER_KEY or the master.key file the server keeps beside the session secret; with neither, nothing
// was ever sealed, so the file is plain text and the command just works on it (and never makes a key itself).
func prepareUsersVault() {
	cfg, err := config.Load(configPath())
	if err != nil {
		return // the command reports a config that does not load
	}
	keyFile := filepath.Join(filepath.Dir(cfg.Server.SessionSecretFile), "master.key")
	if _, err := os.Stat(keyFile); os.Getenv(vault.EnvKey) == "" && err != nil {
		return
	}
	v, err := vault.New(os.Getenv(vault.EnvKey), keyFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "master key:", err)
		os.Exit(1)
	}
	auth.SetUsersVault(v)
}

// setGames implements `crowsnest set-games <username> [game-id,game-id,...]`:
// limits a user to the listed games, or with no list lifts the limit. A running
// server picks the change up within a few seconds.
func setGames(username, list string) error {
	ids, err := auth.ParseGameList(list)
	if err != nil {
		return err
	}
	cfg, err := config.Load(configPath())
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if err := auth.SetGames(cfg.UsersFile, username, ids); err != nil {
		return err
	}
	if len(ids) == 0 {
		fmt.Printf("%s may now use every game\n", strings.ToLower(username))
	} else {
		fmt.Printf("%s is now limited to: %s (a running server picks this up within a few seconds)\n", strings.ToLower(username), strings.Join(ids, ", "))
	}
	return nil
}

// setStartOnly implements `crowsnest set-start-only <username> [game-id,...]`:
// the user may start those games but not stop them (or switch away from them).
// With no list the limit is lifted. A running server picks it up within seconds.
func setStartOnly(username, list string) error {
	ids, err := auth.ParseGameList(list)
	if err != nil {
		return err
	}
	cfg, err := config.Load(configPath())
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if err := auth.SetStartOnly(cfg.UsersFile, username, ids); err != nil {
		return err
	}
	if len(ids) == 0 {
		fmt.Printf("%s may stop every game they can start\n", strings.ToLower(username))
	} else {
		fmt.Printf("%s may start but not stop: %s (a running server picks this up within a few seconds)\n", strings.ToLower(username), strings.Join(ids, ", "))
	}
	return nil
}

// defaultHealthcheckAddr is used when config.yaml can't be loaded (e.g.
// missing/unreadable) — matches config's own default server.addr, so
// healthcheck() and serve() agree on where to look absent any config.
const defaultHealthcheckAddr = "localhost:5000"

// healthcheckAddr converts a server.addr value (e.g. ":5000",
// "0.0.0.0:5000", "127.0.0.1:8080") into a loopback host:port that
// healthcheck() can dial from inside the same container. Falls back to
// defaultHealthcheckAddr if addr can't be parsed as a host:port.
func healthcheckAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return defaultHealthcheckAddr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	return net.JoinHostPort(host, port)
}

// healthcheck is invoked as `crowsnest healthcheck` from the Dockerfile's
// HEALTHCHECK instruction — an in-process HTTP GET, avoiding a curl
// dependency in the runtime image. Reads config.yaml to find the port serve()
// actually bound (server.addr defaults to :5000, but is user-configurable),
// so this stays correct if that's ever changed. Returns a process exit code
// (0 = healthy).
func healthcheck() int {
	addr := defaultHealthcheckAddr
	if cfg, err := config.Load(configPath()); err == nil {
		addr = healthcheckAddr(cfg.Server.Addr)
	}

	loopback := netip.MustParseAddr("127.0.0.1")
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return probe(loopback, 5000, "/healthz")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return probe(loopback, 5000, "/healthz")
	}
	ip, err := netip.ParseAddr(host)
	if err != nil { // "localhost" or another name: the loopback address
		ip = loopback
	}
	return probe(ip, port, "/healthz")
}

// probe does one HTTP GET and returns 0 when it answers 200. A healthcheck
// only ever asks the container about itself, so the caller picks nothing but
// a port: the scheme and path come from the fixed set below, and redirects
// are never followed. The URL is built here from
// those constants plus an integer, never from the argument's text.
func probe(host netip.Addr, port int, path string) int {
	if !host.IsValid() || port < 1 || port > 65535 {
		fmt.Fprintf(os.Stderr, "healthcheck: bad port %d\n", port)
		return 1
	}
	var fixedPath string
	switch path {
	case "/healthz":
		fixedPath = "/healthz"
	case "/_ping":
		fixedPath = "/_ping"
	default:
		fmt.Fprintf(os.Stderr, "healthcheck: path %q is not one of /healthz, /_ping\n", path)
		return 1
	}
	// The request URL is a constant; where it really goes is decided by the
	// dialer, which ignores the URL's host and connects only to the address we
	// were given.
	dest := netip.AddrPortFrom(host, uint16(port)).String()
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			Proxy: nil, // never via HTTP_PROXY
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "tcp", dest)
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	target := "http://healthcheck.invalid" + fixedPath
	resp, err := client.Get(target)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "%s%s returned %d\n", dest, fixedPath, resp.StatusCode)
		return 1
	}
	return 0
}

// probeArg runs probe for a `healthcheck URL` argument, which must be plain
// http on a loopback address with a port and no credentials. Only its port
// and path are used; the host is always 127.0.0.1.
func probeArg(raw string) int {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil {
		fmt.Fprintf(os.Stderr, "healthcheck: want http://127.0.0.1:PORT/path, got %q\n", raw)
		return 1
	}
	if ip := net.ParseIP(u.Hostname()); u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		fmt.Fprintf(os.Stderr, "healthcheck: %q is not a loopback address\n", u.Hostname())
		return 1
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck: %q has no numeric port\n", raw)
		return 1
	}
	return probe(netip.MustParseAddr("127.0.0.1"), port, u.Path)
}

// sessionAllowed reports whether a session's user may still be signed in: a
// password user while password sign-in is on, or a name on the Google
// allowlist. This is what ends a removed user's session (within seconds, as
// the users file is watched) instead of letting it run out its TTL.
// hasAdmin reports whether any user in the file resolves to the admin role.
func hasAdmin(users auth.Users) bool {
	for _, u := range users {
		if u.EffectiveRole() == auth.RoleAdmin {
			return true
		}
	}
	return false
}

func sessionAllowed(users func() auth.Users, google *auth.GoogleLogin, oidc *auth.OIDCLogin, passwordDisabled func() bool) func(string) bool {
	return func(name string) bool {
		if google != nil {
			if google.Allows(name) {
				return true
			}
		}
		if oidc.Allows(name) {
			return true
		}
		if passwordDisabled() {
			return false
		}
		rec, ok := users()[name]
		return ok && rec.Hash != ""
	}
}

// googleLogin builds Google sign-in from config and the environment, or
// returns nil when auth.google isn't configured. Missing or malformed values
// are a startup error rather than a silently disabled login.
func googleLogin(cfg *config.Config) (*auth.GoogleLogin, error) {
	g := cfg.Auth.Google
	if g == nil {
		return nil, nil
	}
	clientID, secret := os.Getenv(g.ClientIDEnv), os.Getenv(g.ClientSecretEnv)
	if clientID == "" || secret == "" {
		return nil, fmt.Errorf("auth.google: %s and %s must both be set", g.ClientIDEnv, g.ClientSecretEnv)
	}
	return &auth.GoogleLogin{
		ClientID:     clientID,
		ClientSecret: secret,
		RedirectURL:  g.RedirectURL,
	}, nil
}

// importLegacyGoogleUsers carries the old CROWSNEST_GOOGLE_USERS allowlist
// (name=email pairs) into the users file, once, so the dashboard is the only
// place the list is kept from then on. A marker file records that it ran, so
// an email removed in the dashboard doesn't come back at the next start. While
// the users file is still empty (first-run setup not done) it waits.
func importLegacyGoogleUsers(cfg *config.Config, userStore *auth.UserStore) {
	g := cfg.Auth.Google
	if g == nil {
		return
	}
	gu, err := auth.ParseGoogleUsers(os.Getenv(g.UsersEnv))
	if err != nil {
		return // unset, empty or malformed: nothing to import
	}
	marker := filepath.Join(filepath.Dir(cfg.Server.SettingsFile), "google-users-imported")
	if _, err := os.Stat(marker); err == nil {
		log.Printf("notice: %s is ignored; Google sign-in is allowed per user under Settings, Users (imported earlier)", g.UsersEnv)
		return
	}
	if all, err := auth.LoadUsers(cfg.UsersFile); err == nil && len(all) == 0 {
		log.Printf("notice: %s will be imported into the users file once the first admin exists (restart after setup)", g.UsersEnv)
		return
	}
	imported, skipped, err := auth.ImportGoogleEmails(cfg.UsersFile, gu)
	if err != nil {
		log.Printf("warning: could not import %s into %s: %v", g.UsersEnv, cfg.UsersFile, err)
		return
	}
	if len(imported) > 0 {
		log.Printf("auth: imported Google emails from %s into %s: %s. Manage them under Settings, Users from now on; the variable can be removed", g.UsersEnv, cfg.UsersFile, strings.Join(imported, ", "))
		_, _ = userStore.Reload()
	}
	for _, e := range skipped {
		log.Printf("warning: %s not imported: that user already has a different Google email (one per user)", e)
	}
	if err := os.WriteFile(marker, []byte("done\n"), 0o600); err != nil {
		log.Printf("warning: could not write %s: %v", marker, err)
	}
}

// buildNotifier makes the notifier every part of the panel posts through: one per channel that is set up, all
// sharing status so the dashboard can say when sending fails. channels names the ones in use.
func buildNotifier(n config.NotificationsConfig, status *notify.Status, mentions *notify.Mentions) (channels []string, all notify.Notifier) {
	var m notify.Multi
	if v := envValue(n.DiscordWebhookURLEnv); v != "" {
		m, channels = append(m, &notify.Discord{WebhookURL: v, Status: status, Mentions: mentions}), append(channels, "discord")
	}
	if v := envValue(n.NtfyURLEnv); v != "" {
		m, channels = append(m, &notify.Ntfy{URL: v, Token: envValue(n.NtfyTokenEnv), Status: status}), append(channels, "ntfy")
	}
	if v := envValue(n.WebhookURLEnv); v != "" {
		m, channels = append(m, &notify.Webhook{URL: v, Status: status}), append(channels, "webhook")
	}
	return channels, m
}

func envValue(name string) string {
	if name == "" {
		return ""
	}
	return os.Getenv(name)
}

// Deadlines for requests that carry a body. A client that sends the headers and then trickles the body would hold a
// connection (and its goroutine) for as long as it likes; ReadHeaderTimeout does not cover that. GET streams (logs,
// progress, events) are left alone: a read deadline also ends the watch for a closed connection, which would cut an
// open stream short.
var (
	bodyReadTimeout  = 60 * time.Second // all of the request, headers and body
	bodyWriteTimeout = 5 * time.Minute  // a start or restore that holds the request open
)

func bodyDeadlines(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			rc := http.NewResponseController(w)
			now := time.Now()
			_ = rc.SetReadDeadline(now.Add(bodyReadTimeout))
			_ = rc.SetWriteDeadline(now.Add(bodyWriteTimeout))
		}
		next.ServeHTTP(w, r)
	})
}
