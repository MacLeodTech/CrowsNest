# CrowsNest — Roadmap

Single source of truth for work that is **still to do**. Finished work lives in
[`CHANGELOG.md`](CHANGELOG.md); the design detail behind the modular-games rework is in
[`docs/modularization-plan.md`](docs/modularization-plan.md). When an item lands, delete it here and add it to
`CHANGELOG.md` with the date.

Origin: a full-repo review (2026-09-12), the modular-games design review, the accounts/settings review (2026-11-08/09)
and a full review at `432053b` (2026-11-18; `go vet`, `go test ./...` and `govulncheck` clean, no exploitable issue
found). The roadmap was audited against the code on 2026-11-18: items already done or already designed away were
removed, and the former tracks A, B and C were merged into the sections below so each item appears once.

Phases 0, 1, 3, 4, 5 and 6 of the modular-games rework are done (see `CHANGELOG.md`).

## Priority order (updated 2026-11-18)

### Now: finish the idle-shutdown fix (found 2026-12-01)

Prod Palworld ran 1d 8h with no players because idle and night shutdown never saw it online (a state-hub observer
that ended while its game was out of the registry was never restarted). Fixed in v0.16.33 (PR #100, merged and
released 2026-12-02) and running on prod. The card now also says "Auto-stop: waiting for a player count" when it
can't read players. What the 2026-12-02 prod test showed: the countdown appeared (57 minutes), and the stale-reading
warning fired when Docker became unreachable. The auto-stop itself is **not yet confirmed**: the host ran out of
memory from about 08:57 (load average 246, kernel OOM kills at 08:57, 09:04 and 09:10; `rust-analyzer`, a `rust-lld`
link and headless Chrome were among the victims), Docker timed out, and the owner stopped Palworld at 09:10, before
the one-hour grace (due 09:17) ended. Left, to do in a quiet spot in the day (**no builds, rust-analyzer or e2e runs
on the prod host while testing**; check `free -h` and swap first):

- [ ] **Re-run the Palworld idle test.** Start it through the panel (so the start backup runs), leave it empty and
  check, in order:
  1. the card shows an idle countdown from about 60:00 (or "waiting for a player count", which would mean the count
     can't be read; tell me and check the logs);
  2. `crowsnest_game_up{game="palworld"}` reads 1 in `/metrics`;
  3. about one hour after the start the game stops by itself, the History page has an `auto_stop` entry ("idle: no
     players for 1h0m0s") and a stop backup ran;
  4. to see the shorter 20-minute grace, join and leave once before waiting.
  Panel log lines to look for: `idleshutdown: stopping palworld after 1h0m0s with no players`. A line such as
  `idleshutdown: no reading for palworld` or `the reading ... is ... old` means the observer is not feeding it.
- [ ] **Check the Valheim and Windrose observers.** Start each once through the panel; the card should show a player
  count (or the waiting note) and `crowsnest_game_up` should read 1. Neither has been started since the fix.
- [ ] **Night shutdown.** Leave an empty game running past 23:00; it should stop between 23:00 and 05:00 with a
  `night shutdown` notice and history entry.
- [ ] **Stop save timeout.** On the 09:10 stop, Palworld's pre-stop save call timed out
  (`exclusivity: prepare stop of palworld: ... context deadline exceeded`) while the host was starved, and the panel
  stopped anyway. Not a bug on its own, but check on a healthy stop that the save succeeds and the stop backup holds
  the latest world.
- [ ] **Host memory pressure (found 2026-12-02).** Palworld is capped at 10 GB on a 15 GB host that also runs dev
  tools, the runners and other stacks; one memory spike froze the host and Docker. Decide on a guard: memory limits or
  a lower priority for the dev user slice, fewer concurrent builds, or a bigger swap/RAM plan. Check `journalctl -k |
  grep -i oom` for the trigger when it happens again.

### Then: live checks on prod (one play session each)

Palworld, Valheim and Windrose passed their restored-world play-tests on 2026-11-18 (see `CHANGELOG.md`). Left:

- [ ] **Windrose join from outside the LAN** by invite code `TwoManSquad`, on the macvlan setup (`dockervlan`
  10.0.1.16, games net 192.168.0.50; the Windrose+ dashboard answers on :8780). Check the firewall for `:5001` and the
  game ports.
- [ ] **Windrose Files-tab edit** (the world-settings form) on a running server with a real save, then a restart to
  apply it (the image's updater applies it; not tried yet).
- [ ] **Valheim crossplay** join code and player names with `CROSSPLAY=1` (the log patterns come from the known
  format, not a capture).
- [ ] **Idle and night auto-stop with real Discord notices.** Set `DISCORD_WEBHOOK_URL` on prod first (the channel
  only accepts discord.com addresses). Notices are verified on the test stack (start, stop, backup, restore, crash
  loop, offsite) but not on Discord itself. A game gets a fixed one-hour grace until a player has been seen, so this
  is slow; the earlier test stack was torn down on 2026-11-17, so run it on prod during normal play. Also check a
  crash notice (crash detection itself passed on 2026-11-18).

### Next: data safety and ops

- [ ] **Valheim stop backup is taken before the shutdown save.** Valheim has no on-demand save, so the panel's stop
  backup runs first and holds the previous autosave (seen 2026-11-18: backup had `_main.3` at 07:10:15, the shutdown
  save wrote `_main.4` at 07:10:18). The world is safe, but a restore loses up to one autosave interval. Confirmed
  still open: modules only have `pre_stop` steps, nothing runs after the container exits. Likely fix: for games with
  no `pre_stop` save, take a second backup after exit. Check Palworld's stop backup too (it autosaves every 30
  seconds, so the gap should be small).
- [ ] **Set up the offsite backups sidecar on prod.** Today the only copies of the worlds are on the same disk
  (`game-backups`, `game-backups-temp`).
- [ ] **Restore drill on prod Palworld** from a panel backup (`restore`, `restore_binds` and the `palworld-restore`
  scope are in place; never run there). See `docs/backups.md`. Restore is verified on a real Minecraft world
  (2026-11-16) and on a config-file game on the test stack; Valheim, Source, 7 Days to Die and Don't Starve Together
  are unchecked on real worlds. Config-file games back up inside their own data and would need the bind added by hand.
- [ ] **Commit the CrowsNest parts of `~/docker`** (compose, config, policy, README). They are uncommitted and mixed
  with unrelated edits, so commit selectively.
- [ ] **Passkeys on a phone and a security key** (Windows Hello is done).
- [ ] **Clean up** `~/docker/storage/retired-prod` and `game-backups-temp` once offsite backups and the restore drill
  are confirmed. Also note the Valheim config `backups` folder was not restored.

### Then: hardening and small fixes

Nothing left here that can be built without a live host; see the sections above and below.

### STRIDE threat model follow-ups (2026-11-19)

The review and its fixes are in `CHANGELOG.md` and the findings table is in `docs/threat-model.md`. Left:

- [ ] **Finish turning the new protections on in prod** (2026-11-19: `GUARD_ALLOW_FROM`, `max_memory: 12g` and the
  `/metrics` token are live; Valheim and Windrose got `runtime.memory` for it). What `crowsnest doctor` still warns
  about on prod:
  - the games and backups disks are not mounted `nosuid,nodev`. `/home/plex/docker/storage` is one ext4 disk
    (fstab line 20, `defaults`). A scan found no setuid files or device nodes on it, so the remount is safe: add
    `nosuid,nodev` to that fstab line, `sudo mount -o remount,nosuid,nodev /home/plex/docker/storage`, re-run doctor
    (needs root; see `docs/operating.md`);
  - `DISCORD_WEBHOOK_URL` is not set, so no Discord notices go out, including the audit anchor (set it in `.env`,
    restart the panel, then confirm the anchor notice arrives; see the live check above);
  - `jeff` and `scott` still have stored password hashes in `users.env` though password login is off (remove them);
  - enrol TOTP or a passkey on every admin (check the Users page).
- [ ] **Lockout from a new address** is still possible while an attack on one name runs: the per-user throttle
  exempts only addresses that user signed in from in the last 30 days (now kept in `known-addrs.json`). A progressive
  delay instead of a block, or a second factor that bypasses it, would close the rest.

### Features to consider

- [ ] **`files:` entries for the Source, Don't Starve Together and 7 Days to Die modules.** Parked by the owner on
  2026-11-17. The modules live in the modules repository; confirm each config path against the real image first. Also
  a stopped-game edit for games set up in `config.yaml` (low value).
- [ ] **Discord slash commands** (`/start`, `/stop`, `/status`). Parked by the owner on 2026-11-12. Needs a Discord
  application and its public key before it can start.
- [ ] **Tier 2 adapter-sidecar contract** (modular games, Phase 2), only when a module needs it.

### Operating notes

- A stop or start of a game done outside the panel (plain `docker`) skips its backup, so test starts on prod should go
  through the panel.

## Considered, not doing

- Go `plugin` package or in-process plugins: they would run inside the panel's trust boundary. WASM (wazero) stays an
  option once the adapter contract is stable.
- Re-reading the registry on a change notice instead of every 5 seconds: the poll is an in-memory read and the hub
  already has a reconcile signal, so there is nothing to save.
- Installing a module whose image the policy does not list from the dashboard: by design the dashboard cannot grant
  it; the card shows the exact block to add to `policy.yaml` and the guard picks it up within seconds.
- A one-shot stats call: `Stats()` already takes one sample and diffs against the cached previous one.
