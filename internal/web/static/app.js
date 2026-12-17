// Dashboard: vessel cards (status, start/stop/switch, panels), fleet banner,
// logbook and host health. callAPI, checkOK, errorText, toast, openModal and
// confirmAction come from api.js.
const POLL_INTERVAL_MS = 5000;
const HEALTH_POLL_MS = 30000;
const STATS_POLL_MS = 3000;
const INFO_POLL_MS = 30000; // the fact sheet barely changes; every poll is a call to the game server
const BACKUPS_POLL_MS = 5000;
const MAX_LOG_LINES = 300;
const MAX_CONSOLE_LINES = 300;

const logSources = {};
const progressSources = {};
const progressDone = {};      // id -> true once a run's progress hit 100%
const shownStartErrors = {};  // id -> start_error_at already toasted
const panelTimers = {};       // id -> poll handle of the open tab (stats, info, backups)
const openTab = {};           // id -> name of the card's open tab, if any

// poll runs fn every ms like setInterval, but skips ticks while the tab is
// hidden and fires once immediately when it becomes visible again. Returns a
// handle for stopPoll.
function poll(fn, ms) {
  const handle = { fn, id: setInterval(() => { if (!document.hidden) fn(); }, ms) };
  handle.onVisible = () => { if (!document.hidden) fn(); };
  document.addEventListener("visibilitychange", handle.onVisible);
  return handle;
}

function stopPoll(handle) {
  clearInterval(handle.id);
  document.removeEventListener("visibilitychange", handle.onVisible);
}

function cardFor(id) {
  return document.querySelector(`.game-card[data-id="${CSS.escape(id)}"]`);
}

const isOffline = (card) => card.dataset.status === "offline";

// applyButtons: Start makes sense only for a stopped/unknown game; Stop only for one that's running or coming up.
function applyButtons(card, status) {
  card.querySelector(".start-btn").disabled = ["online", "starting", "stopping"].includes(status);
  card.querySelector(".stop-btn").disabled = status === "offline" || status === "stopping";
}

// setCrashLooping marks the card's badge while the game is over the crash-loop
// threshold: status alone reads "online" between restarts.
function setCrashLooping(id, looping) {
  const card = cardFor(id);
  if (!card) return;
  const badge = card.querySelector(".status");
  if (!badge) return;
  const text = badge.querySelector(".status-text");
  const status = card.dataset.status;
  const show = !!looping && status !== "offline" && status !== "stopping";
  badge.classList.toggle("status-crashloop", show);
  if (show) {
    text.textContent = "crash-looping";
    badge.title = "This game keeps crashing and restarting. Stop it or check its logs.";
  } else {
    badge.removeAttribute("title");
  }
}

// setUpdateAvailable shows the "new version available" row (admins only: the server sends the flag only to them).
// Updating recreates the container, so the button works only while the game is stopped.
function setUpdateAvailable(id, on) {
  const card = cardFor(id);
  const row = card && card.querySelector(".card-update");
  if (!row) return;
  card.dataset.update = on ? "1" : "";
  row.hidden = !on;
  const btn = row.querySelector(".card-update-btn");
  const stopped = card.dataset.status === "offline";
  btn.disabled = !stopped;
  btn.title = stopped ? "" : "Stop the game first: the container is recreated on the new image";
}

async function updateImage(card) {
  const id = card.dataset.id, name = card.dataset.name;
  const ok = await confirmAction({
    eyebrow: "Refit",
    title: `Update ${name}?`,
    message: "This pulls the image again. If it points to a new image, the container is recreated on it (the data folder is kept) and the current image is kept for Roll back on the Games page. Back up first: a world saved by a newer version may not load in an older one.",
    confirmLabel: "Update image",
  });
  if (!ok) return;
  const res = await callAPI(`/api/managed/games/${encodeURIComponent(id)}/refresh`, { method: "POST" });
  if (!res.ok) { toast(await errorText(res, "Update"), "error"); return; }
  toast(`${name}: updating the image. Follow it on the Games page.`, "info");
}

document.addEventListener("click", (e) => {
  const btn = e.target.closest(".card-update-btn");
  if (btn) updateImage(btn.closest(".game-card"));
});

function setStatus(id, status) {
  const card = cardFor(id);
  if (!card) return;
  const prevStatus = card.dataset.status;
  // Until the first poll answers, a server-rendered "unknown" keeps its
  // neutral "checking…" badge rather than flashing the red unknown one.
  if (!(prevStatus === "" && status === "unknown")) {
    const badge = card.querySelector(".status");
    badge.className = `status status-${status}`;
    badge.querySelector(".status-text").textContent = status;
  }
  card.dataset.status = status;

  // Start makes sense only for a stopped/unknown game; Stop only for one
  // that's running or coming up. (A game that's up while a *different* one
  // is chosen still goes through the switch dialog on the server's 409.)
  applyButtons(card, status);
  setUpdateAvailable(id, card.dataset.update === "1");

  // While starting, (re)open the progress stream on every update: it ends
  // early while the image is still being pulled (no container yet), and
  // startProgressTracking is a no-op while one is already open.
  if (status === "starting") {
    if (!progressDone[id]) startProgressTracking(id);
  } else {
    delete progressDone[id];
    stopProgressTracking(id);
  }
  if (prevStatus && prevStatus !== status) {
    const tab = openTab[id] && TABS[openTab[id]];
    if (tab && tab.onStatus) tab.onStatus(id, card, status);
  }
  updateFleet();
}

// listNames joins names as "A", "A and B", "A, B and C".
function listNames(names) {
  if (names.length < 2) return names.join("");
  return `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
}

const playersOf = (c) => parseInt(c.dataset.players, 10) || 0;
const aboard = (n) => (n === 1 ? "1 player aboard" : `${n} players aboard`);

// updateFleet refreshes the status strip from what the cards currently show.
function updateFleet() {
  const cards = [...document.querySelectorAll(".game-card")];
  const active = cards.filter((c) => ["online", "starting"].includes(c.dataset.status));
  const crew = active.reduce((n, c) => n + playersOf(c), 0);

  const hero = document.getElementById("fleet");
  const title = document.getElementById("fleet-title");
  const sub = document.getElementById("fleet-sub");
  hero.classList.toggle("is-active", active.length > 0);

  if (cards.length === 0) {
    title.textContent = "No vessels charted";
    sub.textContent = document.body.hasAttribute("data-admin")
      ? "Add a game on the Games page to see it here."
      : "Ask an admin to add a game.";
  } else if (active.length === 0) {
    title.textContent = "All quiet on the horizon";
    sub.textContent = "No server is running. Pick a vessel below and start it when the crew is ready.";
  } else if (active.length === 1) {
    const c = active[0];
    const name = c.dataset.name;
    if (c.dataset.status === "starting") {
      title.textContent = `${name} is getting under way`;
      sub.textContent = "The server is starting up. It will appear online once it's ready for the crew.";
    } else {
      title.textContent = `${name} is under sail`;
      sub.textContent = `${aboard(crew)}.`;
    }
  } else {
    title.textContent = `${active.length} vessels under way: ${listNames(active.map((c) => c.dataset.name))}`;
    const starting = active.filter((c) => c.dataset.status === "starting").map((c) => c.dataset.name);
    const parts = [`${aboard(crew)} across them.`];
    if (starting.length) parts.push(`${listNames(starting)} ${starting.length === 1 ? "is" : "are"} still getting under way.`);
    sub.textContent = parts.join(" ");
  }

  document.getElementById("stat-vessels").textContent = cards.length;
  document.getElementById("stat-active").textContent = active.length;
  document.getElementById("stat-crew").textContent = crew;
}

function startProgressTracking(id) {
  if (progressSources[id]) return;
  const card = cardFor(id);
  if (!card) return;
  const wrap = card.querySelector(".progress-wrap");
  const bar = card.querySelector(".progress-bar");
  const label = card.querySelector(".progress-label");

  const es = new EventSource(`/api/games/${encodeURIComponent(id)}/startup-progress`);
  progressSources[id] = es;

  es.addEventListener("progress", (e) => {
    const data = JSON.parse(e.data);
    wrap.hidden = false;
    bar.style.width = data.pct + "%";
    label.textContent = data.label;
    if (data.pct >= 100) {
      progressDone[id] = true;
      stopProgressTracking(id);
    }
  });
  es.addEventListener("unsupported", () => {
    progressDone[id] = true;
    stopProgressTracking(id);
  });
  // Stream ended (e.g. still pulling, no container yet): close it but keep
  // the bar showing, and reopen it shortly if the game is still starting.
  es.onerror = () => {
    closeProgressSource(id);
    setTimeout(() => {
      const c = cardFor(id);
      if (c && c.dataset.status === "starting" && !progressDone[id]) startProgressTracking(id);
    }, POLL_INTERVAL_MS);
  };
}

function closeProgressSource(id) {
  const es = progressSources[id];
  if (es) {
    es.close();
    delete progressSources[id];
  }
}

function stopProgressTracking(id) {
  closeProgressSource(id);
  const card = cardFor(id);
  if (card) card.querySelector(".progress-wrap").hidden = true;
}

// setJoinCodes shows values the running server printed itself (a crossplay
// join code) in their own block under the card's connect details.
function setJoinCodes(id, codes) {
  const card = cardFor(id);
  const box = card && card.querySelector(".connect-live");
  if (!box) return;
  const key = JSON.stringify(codes || []);
  if (box.dataset.codes === key) return;
  box.dataset.codes = key;
  box.replaceChildren();
  (codes || []).forEach((c) => {
    const row = document.createElement("div");
    row.className = "connect-row";
    const label = document.createElement("span");
    label.className = "connect-label";
    label.textContent = c.label;
    const code = document.createElement("code");
    code.className = "connect-address";
    code.textContent = c.value;
    const btn = document.createElement("button");
    btn.className = "btn btn-ghost copy-btn";
    btn.type = "button";
    btn.dataset.copy = c.value;
    btn.textContent = "Copy";
    btn.setAttribute("aria-label", `Copy ${card.dataset.name} ${c.label} to clipboard`);
    row.append(label, code, btn);
    box.append(row);
  });
  box.hidden = !(codes && codes.length);
}

function setPlayerCount(id, count) {
  const card = cardFor(id);
  if (!card) return;
  const row = card.querySelector(".crew");
  const el = card.querySelector(".player-count");
  if (count == null) {
    row.hidden = true;
    delete card.dataset.players;
  } else {
    row.hidden = false;
    card.dataset.players = count;
    el.textContent = count === 1 ? "1 player online" : `${count} players online`;
  }
  updateFleet();
}

// ---------- card tabs ----------
// Each card's panels are one tab group: at most one is open. Opening a tab
// starts its stream or poll; closing it, or switching to another, stops it.
// Clicking the open tab closes it.

const tabButton = (card, name) => card.querySelector(`.tab[data-tab="${name}"]`);
const tabPanel = (card, name) => card.querySelector(`[role="tabpanel"][data-panel="${name}"]`);

function stopPanelTimer(id) {
  if (panelTimers[id]) {
    stopPoll(panelTimers[id]);
    delete panelTimers[id];
  }
}

function selectTab(id, name) {
  const card = cardFor(id);
  if (!card) return;
  const current = openTab[id];
  if (current) {
    TABS[current].stop(id, card);
    tabPanel(card, current).hidden = true;
    tabButton(card, current).setAttribute("aria-selected", "false");
    delete openTab[id];
  }
  if (!name || name === current || !TABS[name]) return;
  openTab[id] = name;
  tabPanel(card, name).hidden = false;
  const btn = tabButton(card, name);
  btn.setAttribute("aria-selected", "true");
  focusableTab(card, btn);
  TABS[name].start(id, card);
}

// focusableTab makes btn the tab group's single Tab stop (roving tabindex).
function focusableTab(card, btn) {
  card.querySelectorAll(".tab").forEach((t) => { t.tabIndex = t === btn ? 0 : -1; });
}

function wireTabs(card) {
  const id = card.dataset.id;
  const tabs = [...card.querySelectorAll(".tab")];
  if (!tabs.length) return;
  focusableTab(card, tabs[0]);
  tabs.forEach((btn) => {
    btn.addEventListener("click", () => selectTab(id, openTab[id] === btn.dataset.tab ? null : btn.dataset.tab));
  });
  // Arrow keys move between tabs; Enter or Space opens one. (Moving does not
  // open: every tab starts a stream or a poll.)
  card.querySelector(".tabs").addEventListener("keydown", (e) => {
    const i = tabs.indexOf(document.activeElement);
    if (i < 0) return;
    let next;
    if (e.key === "ArrowRight" || e.key === "ArrowDown") next = tabs[(i + 1) % tabs.length];
    else if (e.key === "ArrowLeft" || e.key === "ArrowUp") next = tabs[(i - 1 + tabs.length) % tabs.length];
    else if (e.key === "Home") next = tabs[0];
    else if (e.key === "End") next = tabs[tabs.length - 1];
    if (!next) return;
    e.preventDefault();
    focusableTab(card, next);
    next.focus();
  });
}

// Game containers often colour their output with ANSI escapes, which a
// <div> would show as garbage boxes.
const ANSI_RE = /\u001b\[[0-9;?]*[A-Za-z]/g;
function stripAnsi(text) {
  return text.replace(ANSI_RE, "");
}

// appendLines adds one row per line to out, follows the newest line unless
// the reader has scrolled back (scroller is the scrolling box), and keeps at
// most max rows.
function appendLines(out, scroller, text, kind, max) {
  const atBottom = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < 24;
  String(text).split("\n").forEach((t) => {
    const line = document.createElement("div");
    if (kind) line.className = `ln-${kind}`;
    line.textContent = t;
    out.appendChild(line);
  });
  while (out.childElementCount > max) out.firstElementChild.remove();
  if (atBottom) scroller.scrollTop = scroller.scrollHeight;
}

// startLogs follows the container's log. With resume the lines already shown
// stay (a stream that ended is picking up again).
function startLogs(id, card, resume) {
  const panel = tabPanel(card, "logs");
  const output = card.querySelector(".log-output");
  if (!resume) {
    output.replaceChildren();
    panel.scrollTop = 0; // empty panel counts as "at the bottom", so it follows
  }
  const es = new EventSource(`/api/games/${encodeURIComponent(id)}/logs`);
  logSources[id] = es;
  // Plain lines arrive as default "message" events; games with a log
  // formatter tag lines warn/error/verbose, which only named listeners see.
  const addLine = (kind) => (e) => appendLines(output, panel, stripAnsi(e.data), kind, MAX_LOG_LINES);
  es.onmessage = addLine("");
  ["warn", "error", "verbose"].forEach((kind) => es.addEventListener(kind, addLine(kind)));
  es.onerror = () => {
    es.close();
    if (logSources[id] !== es) return;
    delete logSources[id];
    appendLines(output, panel, "— stream ended (container stopped?) —", "muted", MAX_LOG_LINES);
  };
}

function stopLogs(id) {
  const es = logSources[id];
  if (es) {
    delete logSources[id];
    es.close();
  }
}

function setStatBar(fillEl, valueEl, pct, text) {
  fillEl.style.width = Math.min(Math.max(pct, 0), 100) + "%";
  fillEl.classList.remove("stat-warn", "stat-danger");
  if (pct >= 90) fillEl.classList.add("stat-danger");
  else if (pct >= 70) fillEl.classList.add("stat-warn");
  valueEl.textContent = text;
}

function clearStatBar(fillEl, valueEl) {
  fillEl.style.width = "0%";
  fillEl.classList.remove("stat-warn", "stat-danger");
  valueEl.textContent = "N/A";
}

function clearStats(card) {
  clearStatBar(card.querySelector(".stat-cpu-fill"), card.querySelector(".stat-cpu-val"));
  clearStatBar(card.querySelector(".stat-mem-fill"), card.querySelector(".stat-mem-val"));
  card.querySelector(".stat-gpu-row").hidden = true;
  card.querySelector(".stat-gpu-mem-row").hidden = true;
}

async function fetchStats(id) {
  const card = cardFor(id);
  if (!card || isOffline(card)) return;
  let res;
  try {
    res = await fetch(`/api/games/${encodeURIComponent(id)}/stats`);
  } catch (err) {
    return; // transient network hiccup; next poll retries
  }
  if (!res.ok) return;
  let d;
  try { d = await res.json(); } catch (err) { return; }
  if (openTab[id] !== "stats" || isOffline(card)) return; // closed or stopped meanwhile

  if (d.cpu != null) {
    const pct = parseFloat(d.cpu);
    setStatBar(card.querySelector(".stat-cpu-fill"), card.querySelector(".stat-cpu-val"), pct, pct.toFixed(1) + "%");
  } else {
    clearStatBar(card.querySelector(".stat-cpu-fill"), card.querySelector(".stat-cpu-val"));
  }

  if (d.mem_pct != null) {
    const pct = parseFloat(d.mem_pct);
    setStatBar(card.querySelector(".stat-mem-fill"), card.querySelector(".stat-mem-val"), pct, `${d.mem_used || "?"} / ${d.mem_total || "?"}`);
  } else {
    clearStatBar(card.querySelector(".stat-mem-fill"), card.querySelector(".stat-mem-val"));
  }

  const gpuRow = card.querySelector(".stat-gpu-row");
  if (d.gpu_util != null) {
    gpuRow.hidden = false;
    const pct = parseFloat(d.gpu_util);
    setStatBar(card.querySelector(".stat-gpu-fill"), card.querySelector(".stat-gpu-val"), pct, pct.toFixed(0) + "%");
  } else {
    gpuRow.hidden = true;
  }

  const gpuMemRow = card.querySelector(".stat-gpu-mem-row");
  if (d.gpu_mem_used != null && d.gpu_mem_total != null) {
    gpuMemRow.hidden = false;
    const used = parseFloat(d.gpu_mem_used);
    const total = parseFloat(d.gpu_mem_total);
    const pct = total > 0 ? (used / total) * 100 : 0;
    setStatBar(card.querySelector(".stat-gpu-mem-fill"), card.querySelector(".stat-gpu-mem-val"), pct, `${d.gpu_mem_used} / ${d.gpu_mem_total}`);
  } else {
    gpuMemRow.hidden = true;
  }
}

// startStats polls the container's figures, or, while the game is offline,
// shows N/A without polling (the status poll restarts it when it comes up).
function startStats(id, card) {
  stopPanelTimer(id);
  const offline = isOffline(card);
  card.querySelector(".stats-note").hidden = !offline;
  if (offline) {
    clearStats(card);
    return;
  }
  fetchStats(id);
  panelTimers[id] = poll(() => fetchStats(id), STATS_POLL_MS);
}

// fetchInfo fills the info panel's key/value list from
// /api/games/{id}/info. Nested values (players, multipliers) are skipped —
// the panel is a flat fact sheet, not a full data browser.
async function fetchInfo(id) {
  const card = cardFor(id);
  if (!card) return;
  let res;
  try {
    res = await fetch(`/api/games/${encodeURIComponent(id)}/info`);
  } catch (err) {
    return; // transient network hiccup; next poll retries
  }
  if (!res.ok) return;
  let data;
  try { data = await res.json(); } catch (err) { return; }
  if (openTab[id] !== "info") return;

  const emptyEl = card.querySelector(".info-empty");
  const fieldsEl = card.querySelector(".info-fields");
  fieldsEl.replaceChildren();

  if (!data.available) {
    emptyEl.textContent = "No info right now. The server may still be starting.";
    emptyEl.hidden = false;
    return;
  }
  emptyEl.hidden = true;
  for (const [key, value] of Object.entries(data)) {
    if (key === "available" || value == null || typeof value === "object") continue;
    const dt = document.createElement("dt");
    dt.textContent = key.replace(/_/g, " ");
    const dd = document.createElement("dd");
    dd.textContent = String(value);
    fieldsEl.append(dt, dd);
  }
}

function startInfo(id, card) {
  stopPanelTimer(id);
  if (isOffline(card)) {
    const emptyEl = card.querySelector(".info-empty");
    card.querySelector(".info-fields").replaceChildren();
    emptyEl.textContent = "Offline: start the server to see its info.";
    emptyEl.hidden = false;
    return;
  }
  fetchInfo(id);
  panelTimers[id] = poll(() => fetchInfo(id), INFO_POLL_MS);
}

// TABS: what opening and closing each tab does. onStatus runs when the
// card's status changes while that tab is open.
const TABS = {
  logs: {
    start: (id, card) => startLogs(id, card, false),
    stop: (id) => stopLogs(id),
    // A stream that ended (container stopped, or not created yet) picks up
    // again once the game is coming up or running.
    onStatus: (id, card, status) => {
      if (!logSources[id] && (status === "starting" || status === "online")) startLogs(id, card, true);
    },
  },
  stats: {
    start: startStats,
    stop: stopPanelTimer,
    onStatus: (id, card, status) => {
      if ((status === "offline") !== !panelTimers[id]) startStats(id, card);
    },
  },
  info: {
    start: startInfo,
    stop: stopPanelTimer,
    onStatus: (id, card, status) => {
      if ((status === "offline") !== !panelTimers[id]) startInfo(id, card);
    },
  },
  backups: {
    start: (id) => {
      stopPanelTimer(id);
      fetchBackups(id);
      panelTimers[id] = poll(() => fetchBackups(id), BACKUPS_POLL_MS);
    },
    stop: stopPanelTimer,
  },
  files: {
    start: (id) => loadFiles(id),
    stop: () => {},
  },
  console: {
    // Reload each time it opens so a Settings change takes effect.
    start: (id) => loadConsole(id),
    stop: (id, card) => { card.querySelector(".console-form").hidden = true; },
  },
};

// Idle countdown: the server reports seconds left on each poll; between polls
// a 1s ticker counts down locally. Hidden once players are aboard.
function setIdleTimer(id, secsLeft, waiting) {
  const card = cardFor(id);
  if (!card) return;
  const hasPlayers = playersOf(card) > 0;
  if (secsLeft == null || hasPlayers) {
    delete card.dataset.idleDeadline;
  } else {
    card.dataset.idleDeadline = String(Date.now() + secsLeft * 1000);
  }
  if (waiting && secsLeft == null) card.dataset.idleWaiting = "1";
  else delete card.dataset.idleWaiting;
  renderIdleTimer(card);
}

function renderIdleTimer(card) {
  const el = card.querySelector(".idle-timer");
  const deadline = parseInt(card.dataset.idleDeadline, 10);
  if (!deadline) {
    const waiting = card.dataset.idleWaiting === "1";
    el.hidden = !waiting;
    if (waiting) el.querySelector(".idle-text").textContent = "Auto-stop: waiting for a player count";
    return;
  }
  const left = Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
  el.hidden = false;
  el.querySelector(".idle-text").textContent = left === 0
    ? "No players: stopping now…"
    : `No players: stops in ${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")}`;
}

setInterval(() => document.querySelectorAll(".game-card").forEach(renderIdleTimer), 1000);

// Keep the sign-in alive while the dashboard is open and looked at. The live stream cannot refresh the session
// cookie, so an ordinary request does it (the server renews a session that has been used for a while).
poll(() => { fetch("/api/health").catch(() => {}); }, 10 * 60 * 1000);

// Docker reachability: pushed by the live stream, or (while polling) checked
// every 30s, and straight away whenever the game list fails to load.
// syncAlerts folds the system banners into one "needs attention" row when more than one is showing, so a bad day
// does not push the servers off the screen. One banner shows as it is.
function syncAlerts() {
  const box = document.getElementById("alerts");
  const toggle = document.getElementById("alerts-toggle");
  if (!box || !toggle) return;
  const live = [...box.querySelectorAll(".banner")].filter((b) => !b.hidden).length;
  const multi = live > 1;
  box.classList.toggle("alerts-multi", multi);
  toggle.hidden = !multi;
  if (!multi) box.classList.remove("open");
  toggle.setAttribute("aria-expanded", String(box.classList.contains("open")));
  document.getElementById("alerts-count").textContent = `${live} things need attention`;
}
const alertsToggle = document.getElementById("alerts-toggle");
if (alertsToggle) alertsToggle.addEventListener("click", () => {
  document.getElementById("alerts").classList.toggle("open");
  syncAlerts();
});

function applyHealth(health) {
  document.getElementById("docker-banner").hidden = health.docker !== false;
  const bb = document.getElementById("backups-banner");
  if (bb) bb.hidden = health.backups !== false;
  const nb = document.getElementById("notify-banner");
  if (nb) {
    const show = health.notify === false && document.body.hasAttribute("data-admin");
    if (show && nb.hidden) showNotifyDetail();
    nb.hidden = !show;
  }
  const ob = document.getElementById("offsite-banner");
  if (ob) {
    const show = health.offsite === false && document.body.hasAttribute("data-admin");
    if (show && ob.hidden) showOffsiteDetail();
    ob.hidden = !show;
  }
  syncAlerts();
}

// A sign-in from a browser or system the person had not used before shows until they dismiss it (also on the
// Account page). Looked up once when the dashboard opens.
async function showSignInNotice() {
  const banner = document.getElementById("signin-banner");
  if (!banner) return;
  try {
    const res = await callAPI("/api/account/profile");
    if (!res.ok) return;
    const n = (await res.json()).new_sign_in;
    if (!n) return;
    document.getElementById("signin-banner-detail").textContent =
      `${n.device}${n.ip ? " (" + n.ip + ")" : ""}, ${new Date(n.at).toLocaleString()}`;
    banner.hidden = false;
  } catch (err) {
    // no banner; the Account page still shows it
  }
}
const signInDismiss = document.getElementById("signin-banner-dismiss");
if (signInDismiss) signInDismiss.addEventListener("click", async () => {
  await callAPI("/api/account/sign-in-notice/dismiss", { method: "POST" });
  document.getElementById("signin-banner").hidden = true;
});
showSignInNotice();

async function showNotifyDetail() {
  try {
    const res = await fetch("/api/notify/status");
    if (!res.ok) return;
    const f = (await res.json()).failing || [];
    document.getElementById("notify-detail").textContent = f.map((c) => `${c.channel}: ${c.error}.`).join(" ");
  } catch (err) {
    // the banner still says something is wrong
  }
}

async function showOffsiteDetail() {
  try {
    const res = await fetch("/api/backups/health");
    if (!res.ok) return;
    const o = (await res.json()).offsite || {};
    document.getElementById("offsite-detail").textContent = o.message || "";
  } catch (err) {
    // the banner still says something is wrong
  }
}

async function refreshHealth() {
  try {
    const res = await fetch("/api/health");
    if (res.ok) applyHealth(await res.json());
  } catch (err) {
    // transient; the next poll retries
  }
}

// applyGames paints one /api/games body (from the stream or a poll).
function applyGames(games) {
  games.forEach((g) => {
    setStatus(g.id, g.status);
    setCrashLooping(g.id, g.crash_looping);
    setUpdateAvailable(g.id, g.update_available);
    setPlayerCount(g.id, g.player_count);
    setJoinCodes(g.id, g.join_codes);
    setIdleTimer(g.id, g.idle_seconds_left, g.idle_waiting);
    // Starts run in the background, so a failure arrives here rather than
    // as the Start button's HTTP response.
    if (g.start_error && shownStartErrors[g.id] !== g.start_error_at) {
      shownStartErrors[g.id] = g.start_error_at;
      if (Date.now() / 1000 - g.start_error_at > 600) return; // stale; don't replay on reload
      const card = cardFor(g.id);
      const name = card ? card.dataset.name : g.id;
      const isStartFailure = !/^(stop failed|switch from )/.test(g.start_error);
      toast(`${name}${isStartFailure ? " failed to start" : ""}: ${g.start_error.slice(-300)}`, "error");
    }
  });
}

async function refreshStatuses() {
  let res;
  try {
    res = await fetch("/api/games");
  } catch (err) {
    refreshHealth();
    return; // transient network hiccup; next poll retries
  }
  if (res.status === 401) {
    window.location.href = "/login";
    return;
  }
  if (!res.ok) {
    refreshHealth();
    return;
  }
  applyGames(await res.json());
}

// Live updates: /api/events pushes the /api/games and /api/health bodies
// whenever they change. While the stream is down, poll both instead, and
// try the stream again every STREAM_RETRY_MS.
const STREAM_RETRY_MS = 30000;
let liveEvents = null;
let fallbackPolls = null;

function startFallbackPolling() {
  if (fallbackPolls) return;
  fallbackPolls = [poll(refreshStatuses, POLL_INTERVAL_MS), poll(refreshHealth, HEALTH_POLL_MS)];
}

function stopFallbackPolling() {
  if (!fallbackPolls) return;
  fallbackPolls.forEach(stopPoll);
  fallbackPolls = null;
}

function connectLiveEvents() {
  if (liveEvents) return;
  if (typeof EventSource === "undefined") {
    refreshStatuses();
    refreshHealth();
    startFallbackPolling();
    return;
  }
  const es = new EventSource("/api/events");
  liveEvents = es;
  es.addEventListener("games", (e) => {
    stopFallbackPolling();
    applyGames(JSON.parse(e.data));
  });
  es.addEventListener("health", (e) => applyHealth(JSON.parse(e.data)));
  es.onerror = () => {
    es.close();
    liveEvents = null;
    refreshStatuses(); // also sends a signed-out tab to the login page
    startFallbackPolling();
    setTimeout(connectLiveEvents, STREAM_RETRY_MS);
  };
}

// confirmSwitch asks which running game to stop in favour of targetId.
// activeIds is every active game; with exactly one the dialog is a plain
// confirm, with several the user picks one (radio group). Resolves to the
// chosen game id, or null if cancelled.
function confirmSwitch(activeIds, targetId) {
  return new Promise((resolve) => {
    const dialog = document.getElementById("conflict-dialog");
    const nameOf = (id) => (cardFor(id) ? cardFor(id).dataset.name : id);
    const choices = document.getElementById("conflict-choices");
    const confirmBtn = document.getElementById("conflict-confirm");
    const cancelBtn = document.getElementById("conflict-cancel");

    choices.querySelectorAll("label").forEach((l) => l.remove());
    const multiple = activeIds.length > 1;
    choices.hidden = !multiple;
    if (multiple) {
      document.getElementById("conflict-message").textContent =
        `Only so many games can run at once. Stop one to start ${nameOf(targetId)}.`;
      activeIds.forEach((id, i) => {
        const label = document.createElement("label");
        label.className = "dialog-choice";
        const input = document.createElement("input");
        input.type = "radio";
        input.name = "conflict-from";
        input.value = id;
        input.checked = i === 0;
        label.append(input, document.createTextNode(nameOf(id)));
        choices.appendChild(label);
      });
      confirmBtn.textContent = "Stop and start";
    } else {
      document.getElementById("conflict-message").textContent =
        `${nameOf(activeIds[0])} is currently running. Stop it and start ${nameOf(targetId)}?`;
      confirmBtn.textContent = "Switch";
    }

    let close;
    const done = (answer) => {
      confirmBtn.removeEventListener("click", onConfirm);
      cancelBtn.removeEventListener("click", onCancel);
      close();
      resolve(answer);
    };
    const onConfirm = () => done(multiple ? choices.querySelector("input:checked").value : activeIds[0]);
    const onCancel = () => done(null);
    confirmBtn.addEventListener("click", onConfirm);
    cancelBtn.addEventListener("click", onCancel);
    close = openModal(dialog, multiple ? choices.querySelector("input:checked") : confirmBtn, onCancel);
  });
}

// withBusy marks a button as working for the duration of an async action.
async function withBusy(btn, fn) {
  btn.classList.add("busy");
  btn.disabled = true;
  try {
    await fn();
  } catch (err) {
    toast("Could not reach the server. Check the connection and try again.", "error");
  } finally {
    btn.classList.remove("busy");
    // Re-derive which buttons should be enabled. With the live stream open its next event carries the new state;
    // fetching here too could paint a state the stream then never repeats (it only sends what changed), leaving the
    // card stuck on it. Without the stream there is nothing else to carry it, so fetch.
    const card = btn.closest(".game-card");
    if (liveEvents && card) applyButtons(card, card.dataset.status);
    else await refreshStatuses();
    if (window.refreshActivity) setTimeout(window.refreshActivity, 1500);
  }
}

async function startGame(id, btn) {
  await withBusy(btn, async () => {
    const path = `/api/games/${encodeURIComponent(id)}`;
    const res = await callAPI(`${path}/start`, { method: "POST" });
    if (res.status === 409) {
      const body = await res.json();
      if (body.busy) {
        toast(body.message.replace(/^exclusivity: /, ""), "info");
        return;
      }
      const active = body.active_games && body.active_games.length ? body.active_games : [body.active_game];
      const from = await confirmSwitch(active, id);
      if (from) {
        const sw = await callAPI(`${path}/switch`, {
          method: "POST",
          body: JSON.stringify({ from }),
        });
        if (sw.status === 409) {
          const b = await sw.json();
          toast((b.message || "That game is busy.").replace(/^exclusivity: /, ""), "info");
        } else {
          await checkOK(sw, "Switch");
        }
      }
      return;
    }
    if (res.status === 429) {
      toast(await errorText(res), "info");
      return;
    }
    await checkOK(res, "Start");
  });
}

async function stopGame(id, btn) {
  await withBusy(btn, async () => {
    await checkOK(await callAPI(`/api/games/${encodeURIComponent(id)}/stop`, { method: "POST" }), "Stop");
  });
}

const ACCENT_RE = /^#[0-9a-f]{6}$/i;

document.querySelectorAll(".game-card").forEach((card) => {
  const id = card.dataset.id;
  // The module's accent colour; the CSP allows setting it through the CSSOM.
  if (ACCENT_RE.test(card.dataset.accent || "")) card.style.setProperty("--vessel", card.dataset.accent);
  const startBtn = card.querySelector(".start-btn");
  const stopBtn = card.querySelector(".stop-btn");
  startBtn.addEventListener("click", () => startGame(id, startBtn));
  stopBtn.addEventListener("click", () => stopGame(id, stopBtn));
  wireTabs(card);
  const backupNow = card.querySelector(".backup-now-btn");
  if (backupNow) backupNow.addEventListener("click", () => backupGame(id, backupNow));

  // Paint the initial (server-rendered) status through the same path as
  // live updates so button states and the status strip match from first paint.
  const status = card.dataset.status;
  card.dataset.status = "";
  setStatus(id, status);
});

connectLiveEvents(); // its first events paint every card and the health banner

// One delegated handler, so buttons added later (join codes) copy too.
document.addEventListener("click", async (ev) => {
  const btn = ev.target.closest(".copy-btn");
  if (!btn) return;
  try {
    await navigator.clipboard.writeText(btn.dataset.copy);
    btn.textContent = "Copied";
    setTimeout(() => { btn.textContent = "Copy"; }, 1500);
  } catch (err) {
    toast("Couldn't copy automatically. Select the text and copy it by hand.", "info");
  }
});

window.addEventListener("beforeunload", () => {
  Object.values(logSources).forEach((es) => es.close());
  Object.values(progressSources).forEach((es) => es.close());
  Object.values(panelTimers).forEach(stopPoll);
  if (liveEvents) liveEvents.close();
});


// Logbook: recent activity plus playtime per player.
(() => {
  const list = document.getElementById("activity-list");
  const wrap = document.getElementById("playtime-wrap");
  const table = document.querySelector("#playtime-table tbody");
  if (!list) return;
  const nameOf = (id) => (id && cardFor(id) ? cardFor(id).dataset.name : id || "");
  const isAdmin = document.body.hasAttribute("data-admin");
  const LOGBOOK_ROWS = 8; // the newest few; the rest sit behind "Show more" so the stats stay on screen
  let expanded = false;
  let events = [];

  const describe = (e) => {
    const game = nameOf(e.game);
    const who = e.actor || "Someone";
    const note = e.detail ? ` (${e.detail})` : "";
    switch (e.kind) {
      case "start": return [`${who} started ${game}`, false];
      case "stop": return [`${who} stopped ${game}${note}`, false];
      case "auto_stop": return [`${game} stopped automatically${note}`, false];
      case "start_failed": return [`${game} failed to start${note}`, true];
      case "stop_failed": return [`${game} failed to stop${note}`, true];
      case "join": return [`${who} joined ${game}`, false];
      case "leave": return [`${who} left ${game}`, false];
      case "crash": return [`${game} crashed (${e.detail})`, true];
      case "crash_loop": return [`${game} is crash-looping (${e.detail})`, true];
      case "settings": return [`${who} changed settings${note}`, false];
      case "users": return [`${who} ${e.detail || "changed users"}`, false];
      case "backup": return [`${who} backed up ${game}${note}`, false];
      case "files": return [`${who} ${e.detail || "edited a file"}`, false];
      case "console": return [`${who} used the ${game} console${note}`, false];
      default: return [`${e.kind} ${game}${note}`, false];
    }
  };
  const duration = (secs) => {
    const h = Math.floor(secs / 3600);
    const m = Math.floor((secs % 3600) / 60);
    return h > 0 ? `${h}h ${m}m` : `${Math.max(m, 1)}m`;
  };

  function renderEvents() {
    list.replaceChildren();
    if (events.length === 0) {
      const li = document.createElement("li");
      li.className = "empty";
      li.textContent = "Nothing logged yet.";
      list.appendChild(li);
      return;
    }
    (expanded ? events : events.slice(0, LOGBOOK_ROWS)).forEach((e) => {
      const li = document.createElement("li");
      const time = document.createElement("time");
      time.dateTime = e.t;
      time.textContent = new Date(e.t).toLocaleString([], { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
      const [text, bad] = describe(e);
      const span = document.createElement("span");
      span.textContent = text;
      if (bad) span.className = "bad";
      li.append(time, span);
      list.appendChild(li);
    });
    if (events.length > LOGBOOK_ROWS) {
      const li = document.createElement("li");
      li.className = "more";
      const b = document.createElement("button");
      b.type = "button";
      b.className = "btn btn-ghost";
      b.setAttribute("aria-expanded", String(expanded));
      b.textContent = expanded ? "Show fewer" : `Show ${events.length - LOGBOOK_ROWS} more`;
      b.addEventListener("click", () => { expanded = !expanded; renderEvents(); });
      li.appendChild(b);
      list.appendChild(li);
    }
  }

  async function refreshActivity() {
    let data;
    try {
      const res = await fetch("/api/activity?limit=25");
      if (!res.ok) return;
      data = await res.json();
    } catch (err) {
      return;
    }
    events = data.events || [];
    data.playtime = data.playtime || [];
    renderEvents();

    table.replaceChildren();
    wrap.hidden = data.playtime.length === 0;
    data.playtime.slice(0, 10).forEach((p) => {
      const tr = document.createElement("tr");
      const a = document.createElement("td");
      a.textContent = `${p.player} · ${nameOf(p.game)}`;
      const b = document.createElement("td");
      b.textContent = duration(p.seconds);
      tr.append(a, b);
      if (isAdmin) {
        const c = document.createElement("td");
        const hide = document.createElement("button");
        hide.type = "button";
        hide.className = "btn btn-ghost row-hide";
        hide.textContent = "Hide";
        hide.setAttribute("aria-label", `Hide ${p.player} from time aboard and play stats`);
        hide.addEventListener("click", () => hidePlayer(p.player));
        c.appendChild(hide);
        tr.appendChild(c);
      }
      table.appendChild(tr);
    });
  }
  // Hidden players (admins): left out of time aboard, play stats and the join and leave lines. Nothing is deleted.
  const hiddenBox = document.getElementById("hidden-players");
  const hiddenList = document.getElementById("hidden-players-list");
  async function refreshHidden() {
    if (!isAdmin || !hiddenBox) return;
    let names;
    try {
      const res = await fetch("/api/players/hidden");
      if (!res.ok) return;
      names = (await res.json()).players || [];
    } catch (err) {
      return;
    }
    hiddenBox.hidden = names.length === 0;
    document.getElementById("hidden-players-summary").textContent = `Hidden players (${names.length})`;
    hiddenList.replaceChildren(...names.map((n) => {
      const li = document.createElement("li");
      const span = document.createElement("span");
      span.textContent = n;
      const b = document.createElement("button");
      b.type = "button";
      b.className = "btn btn-ghost";
      b.textContent = "Show again";
      b.setAttribute("aria-label", `Show ${n} again`);
      b.addEventListener("click", () => setHidden(n, false));
      li.append(span, b);
      return li;
    }));
  }
  async function setHidden(player, hide) {
    const res = await callAPI(`/api/players/${hide ? "hide" : "show"}`, { method: "POST", body: JSON.stringify({ player }) });
    if (!(await checkOK(res, hide ? "Hiding the player" : "Showing the player"))) return;
    toast(hide ? `${player} hidden.` : `${player} shown again.`, "ok");
    refreshActivity();
    refreshHidden();
    if (window.refreshStats) window.refreshStats();
  }
  async function hidePlayer(player) {
    const ok = await confirmAction({
      eyebrow: "Time aboard", title: `Hide ${player}?`,
      message: "They no longer appear in time aboard, play stats or the logbook's join and leave lines. Nothing is deleted: the audit log keeps every event, and you can show them again from Hidden players.",
      confirmLabel: "Hide",
    });
    if (ok) setHidden(player, true);
  }
  refreshActivity();
  refreshHidden();
  poll(refreshActivity, 30000);
  window.refreshActivity = refreshActivity;
})();


// Play stats: time aboard, visits, players, peak and crashes per game over 7, 30 or 90 days, from the activity log.
(() => {
  const wrap = document.getElementById("stats-wrap");
  const list = document.getElementById("stats-list");
  if (!wrap || !list) return;
  const nameOf = (id) => (id && cardFor(id) ? cardFor(id).dataset.name : id || "");
  let days = 30;
  const hours = (secs) => {
    const h = secs / 3600;
    return h >= 10 ? `${Math.round(h)}h` : `${h.toFixed(1)}h`;
  };
  const cell = (label, value) => {
    const d = document.createElement("div");
    const b = document.createElement("b");
    b.textContent = value;
    const s = document.createElement("span");
    s.textContent = label;
    d.append(b, s);
    return d;
  };
  async function refreshStats() {
    let data;
    try {
      const res = await fetch(`/api/play-stats?days=${days}`);
      if (!res.ok) return;
      data = await res.json();
    } catch (err) {
      return;
    }
    list.replaceChildren();
    wrap.hidden = false;
    if (data.games.length === 0) {
      const p = document.createElement("p");
      p.className = "empty";
      p.textContent = `Nobody has played in the last ${days} days.`;
      list.appendChild(p);
      return;
    }
    data.games.forEach((g) => {
      const box = document.createElement("section");
      box.className = "stat-game";
      const h = document.createElement("h4");
      h.textContent = nameOf(g.game);
      const nums = document.createElement("div");
      nums.className = "stat-nums";
      nums.append(cell("aboard", hours(g.player_seconds)), cell("visits", String(g.visits)), cell("players", String(g.players)), cell("most at once", String(g.peak)));
      if (g.crashes > 0) {
        const c = cell("crashes", String(g.crashes));
        c.className = "bad";
        nums.appendChild(c);
      }
      const bars = document.createElement("div");
      bars.className = "stat-bars";
      bars.setAttribute("role", "img");
      bars.setAttribute("aria-label", `Time aboard per day, last ${days} days`);
      const max = Math.max(...g.days.map((d) => d.player_seconds), 1);
      g.days.forEach((d) => {
        const bar = document.createElement("i");
        bar.style.height = Math.max((d.player_seconds / max) * 100, d.player_seconds > 0 ? 6 : 0) + "%";
        bar.title = `${d.date}: ${hours(d.player_seconds)}`;
        bars.appendChild(bar);
      });
      box.append(h, nums, bars);
      if (g.top && g.top.length > 0) {
        const top = document.createElement("p");
        top.className = "stat-top";
        top.textContent = "Most aboard: " + g.top.map((t) => `${t.player} ${hours(t.seconds)}`).join(" · ");
        box.appendChild(top);
      }
      list.appendChild(box);
    });
  }
  wrap.querySelectorAll(".stats-days").forEach((btn) => {
    btn.addEventListener("click", () => {
      days = Number(btn.dataset.days);
      wrap.querySelectorAll(".stats-days").forEach((b) => b.setAttribute("aria-pressed", String(b === btn)));
      refreshStats();
    });
  });
  refreshStats();
  poll(refreshStats, 120000);
  window.refreshStats = refreshStats;
})();


// Host health: memory, load and free disk, refreshed every 15s.
(() => {
  const panel = document.getElementById("host-panel");
  if (!panel) return;
  const gb = (n) => (n / 1024 ** 3).toFixed(n >= 100 * 1024 ** 3 ? 0 : 1);
  const item = (label, value, low, fraction) => {
    const el = document.createElement("span");
    if (low) el.className = "low";
    el.append(`${label} `);
    const b = document.createElement("b");
    b.textContent = value;
    el.appendChild(b);
    if (fraction !== undefined) { // a meter shows how close memory is to the limit games are admitted against
      const m = document.createElement("meter");
      m.min = 0; m.max = 1; m.low = 0.75; m.high = 0.9; m.optimum = 0;
      m.value = Math.min(1, fraction);
      m.setAttribute("aria-label", `${label} used`);
      el.appendChild(m);
    }
    return el;
  };
  async function refreshHost() {
    let h;
    try {
      const res = await fetch("/api/host");
      if (!res.ok) return;
      h = await res.json();
    } catch (err) {
      return;
    }
    const items = [];
    if (h.mem_total > 0) {
      const used = h.mem_total - h.mem_available;
      items.push(item("Memory", `${gb(used)} / ${gb(h.mem_total)} GB`, used / h.mem_total > 0.92, used / h.mem_total));
    }
    if (h.cores > 0 && h.load1 >= 0) { // load average per core: 100% means every core is fully used
      const busy = h.load1 / h.cores;
      items.push(item("CPU", `${Math.round(busy * 100)}% busy`, busy > 0.9, busy));
    }
    (h.disks || []).forEach((d) => {
      if (d.total === 0) return;
      items.push(item(`Disk ${d.path}`, `${gb(d.free)} GB free`, d.free / d.total < 0.1));
    });
    panel.replaceChildren(...items);
    panel.hidden = items.length === 0;
  }
  refreshHost();
  poll(refreshHost, 15000);
})();


// Backups panel (admins only): list the game's backup files, take a new one.
async function fetchBackups(id) {
  const card = cardFor(id);
  if (!card) return;
  let data;
  try {
    const res = await fetch(`/api/games/${encodeURIComponent(id)}/backups`);
    if (!res.ok) return;
    data = await res.json();
  } catch (err) {
    return;
  }
  const note = card.querySelector(".backups-note");
  const list = card.querySelector(".backups-list");
  note.textContent = data.restoring ? "Restoring…" : data.running ? "Backing up…" : data.unavailable ? "Start the game to list or take backups." : "";
  card.querySelector(".backup-now-btn").disabled = !!data.running || !!data.unavailable;
  list.replaceChildren();
  const mb = (n) => (n >= 1024 ** 3 ? `${(n / 1024 ** 3).toFixed(1)} GB` : `${(n / 1024 ** 2).toFixed(1)} MB`);
  data.files.forEach((f) => {
    const li = document.createElement("li");
    const name = document.createElement("span");
    name.textContent = f.name;
    const meta = document.createElement("span");
    meta.textContent = `${mb(f.size)} · ${new Date(f.time).toLocaleString([], { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" })}`;
    li.append(name, meta);
    if (data.restorable) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "btn btn-ghost restore-btn";
      btn.textContent = "Restore";
      btn.disabled = !!data.running;
      btn.addEventListener("click", () => restoreGame(id, f.name, btn));
      li.appendChild(btn);
    }
    list.appendChild(li);
  });
}

async function restoreGame(id, file, btn) {
  const name = cardFor(id).dataset.name;
  const password = await confirmAction({
    title: `Restore ${name}?`,
    message: `This stops ${name}, replaces its current world with ${file}, and starts it again if it was running. ` +
      "A fresh backup of the current world is taken first. Players will be disconnected. Enter your password to confirm.",
    confirmLabel: "Restore",
    danger: true,
    eyebrow: "Restore",
    askPassword: true,
  });
  if (!password) return;
  btn.disabled = true;
  const send = (withoutBackup) => callAPI(`/api/games/${encodeURIComponent(id)}/restore`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ file, password, without_backup: withoutBackup }),
  });
  let res = await send(false);
  if (res.status === 428) { // a stopped game cannot be backed up first
    const again = await confirmAction({
      title: `${name} is stopped`,
      message: "Its current world cannot be backed up while it is stopped, so restoring replaces it with no way back. Restore anyway?",
      confirmLabel: "Restore without a backup",
      danger: true,
      eyebrow: "Restore",
    });
    if (!again) { btn.disabled = false; return; }
    res = await send(true);
  }
  if (res.status === 409 || res.status === 400) toast(await errorText(res), "info");
  else if (await checkOK(res, "Restore")) toast(`${name}: restoring ${file}.`, "ok");
  fetchBackups(id);
}

async function backupGame(id, btn) {
  btn.disabled = true;
  const res = await callAPI(`/api/games/${encodeURIComponent(id)}/backup`, { method: "POST" });
  if (res.status === 409) toast(await errorText(res), "info");
  else if (await checkOK(res, "Backup")) toast(`${cardFor(id).dataset.name}: backup started.`, "ok");
  fetchBackups(id);
}


// Console panel (admins only): fixed actions per game, plus a raw RCON box
// when an admin has enabled it in Settings. Output is shown as text only.
function consoleLog(card, text, kind) {
  const out = card.querySelector(".console-output");
  appendLines(out, out, text, kind, MAX_CONSOLE_LINES);
}

async function consoleCall(id, kind, payload, label) {
  const card = cardFor(id);
  consoleLog(card, `> ${label}`, "cmd");
  try {
    const res = await callAPI(`/api/games/${encodeURIComponent(id)}/console/${kind}`, { method: "POST", body: JSON.stringify(payload) });
    if (res.ok) consoleLog(card, (await res.json()).output || "(no output)");
    else consoleLog(card, `! ${await errorText(res)}`, "error");
  } catch (err) {
    consoleLog(card, "! request failed", "error");
  }
}

// confirmDanger asks before a console action marked danger (kick, ban,
// shut down…). Resolves true for actions that are not dangerous.
function confirmDanger(card, action, detail) {
  if (!action.danger) return Promise.resolve(true);
  return confirmAction({
    eyebrow: "Console",
    title: `${action.label} on ${card.dataset.name}?`,
    message: detail ? `This runs “${action.label} ${detail}” on the game server.` : `This runs “${action.label}” on the game server.`,
    confirmLabel: action.label,
    danger: true,
  });
}

async function loadConsole(id) {
  const card = cardFor(id);
  let data;
  try {
    const res = await fetch(`/api/games/${encodeURIComponent(id)}/console`);
    if (!res.ok) return;
    data = await res.json();
  } catch (err) {
    return;
  }
  const bar = card.querySelector(".console-actions");
  const form = card.querySelector(".console-form");
  const fieldsEl = card.querySelector(".console-fields");
  const raw = card.querySelector(".console-raw");
  const note = card.querySelector(".console-note");
  bar.replaceChildren();
  form.hidden = true;
  let current = null;
  data.actions.forEach((a) => {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "btn btn-ghost" + (a.danger ? " btn-danger" : "");
    b.textContent = a.label;
    b.addEventListener("click", async () => {
      if (!a.fields || a.fields.length === 0) {
        form.hidden = true;
        if (!(await confirmDanger(card, a))) return;
        consoleCall(id, "action", { action: a.id }, a.label);
        return;
      }
      current = a;
      fieldsEl.replaceChildren();
      a.fields.forEach((f) => {
        const label = document.createElement("label");
        label.textContent = f.label;
        const input = document.createElement("input");
        input.type = "text";
        input.name = f.name;
        input.required = !f.optional;
        input.maxLength = 200;
        input.autocomplete = "off";
        label.appendChild(input);
        fieldsEl.appendChild(label);
      });
      form.hidden = false;
      fieldsEl.querySelector("input").focus();
    });
    bar.appendChild(b);
  });
  form.onsubmit = async (e) => {
    e.preventDefault();
    if (!current) return;
    const action = current;
    const args = {};
    new FormData(form).forEach((v, k) => { args[k] = String(v); });
    const detail = Object.values(args).filter(Boolean).join(" ");
    if (!(await confirmDanger(card, action, detail))) return;
    consoleCall(id, "action", { action: action.id, args }, `${action.label} ${detail}`.trim());
    form.hidden = true;
  };
  card.querySelector(".console-cancel").onclick = () => { form.hidden = true; };
  raw.hidden = !data.raw_enabled;
  raw.onsubmit = (e) => {
    e.preventDefault();
    const input = raw.querySelector(".console-raw-input");
    const command = input.value.trim();
    if (!command) return;
    input.value = "";
    consoleCall(id, "raw", { command }, command);
  };
  note.textContent = data.raw_available && !data.raw_enabled ? "The raw console is off. An admin can enable it in Settings." : "";
}

// ---- Files tab: edit the config files a module declares (admins).

const filesState = {}; // game id -> { files, file, sha256, original }

function filesNote(card, text) { card.querySelector(".files-note").textContent = text; }

// Link to the module's documentation for the open file, when it gives one (https only; the server checks too).
function filesDocs(card, f) {
  const p = card.querySelector(".files-docs");
  const a = p.querySelector("a");
  const ok = f && typeof f.docs === "string" && /^https:\/\//.test(f.docs);
  p.hidden = !ok;
  if (!ok) { a.removeAttribute("href"); return; }
  a.href = f.docs;
  let host = f.docs;
  try { host = new URL(f.docs).host; } catch (err) { /* keep the raw text */ }
  a.textContent = `Documentation for ${f.label} (${host})`;
}

// True when every line break in text is CRLF (a file with a mix is left as it is).
function usesCRLF(text) { return text.includes("\r\n") && !/(^|[^\r])\n/.test(text); }
// The editor works in LF: fromDisk converts a CRLF file for it, toDisk puts the CRLF back for saving.
function fromDisk(text, crlf) { return crlf ? text.replace(/\r\n/g, "\n") : text; }
function toDisk(text, crlf) { return crlf ? text.replace(/\r?\n/g, "\r\n") : text; }

function lineDiff(a, b) {
  const count = (lines) => lines.reduce((m, l) => m.set(l, (m.get(l) || 0) + 1), new Map());
  const ca = count(a.split("\n")), cb = count(b.split("\n"));
  let added = 0, removed = 0;
  cb.forEach((n, l) => { added += Math.max(0, n - (ca.get(l) || 0)); });
  ca.forEach((n, l) => { removed += Math.max(0, n - (cb.get(l) || 0)); });
  return { added, removed };
}

// ---- Files tab: settings as a form. A file with one long "OptionSettings=(A=1,B=2,...)" line (Palworld) is shown
// one setting per line in the text view and as a labelled field per setting in the form view. The textarea
// stays the source of truth; the form rewrites it, and saving folds it back into the single line the game reads.
// Anything optionsettings.js does not fully understand is left exactly as it was.

function optionsView(card) {
  return {
    bar: card.querySelector(".files-views"),
    form: card.querySelector(".files-form"),
    text: card.querySelector(".files-text"),
    filter: card.querySelector(".files-filter"),
    only: card.querySelector(".files-changed-only input"),
    count: card.querySelector(".files-changed-count"),
    formBtn: card.querySelector(".files-view-form"),
    textBtn: card.querySelector(".files-view-text"),
  };
}

function setOptionsMode(card, st, mode) {
  const v = optionsView(card);
  if (mode === "form") {
    const world = st.form === "world";
    const model = world ? WorldDescription.parse(v.text.value) : OptionSettings.parse(v.text.value);
    if (!model) { toast(world ? "The text no longer reads as a world settings file, so it can't be shown as a form. Fix it in the text view." : "The text no longer reads as a list of settings, so it can't be shown as a form. Fix it in the text view.", "error"); mode = "text"; }
    else if (world) renderWorldForm(card, st, model);
    else renderOptionsForm(card, st, model);
  }
  st.mode = mode;
  v.form.hidden = mode !== "form";
  v.text.hidden = mode === "form";
  v.filter.hidden = v.only.parentElement.hidden = mode !== "form";
  v.formBtn.setAttribute("aria-pressed", String(mode === "form"));
  v.textBtn.setAttribute("aria-pressed", String(mode === "text"));
  if (mode === "text") v.count.textContent = "";
}

function renderOptionsForm(card, st, model) {
  const v = optionsView(card);
  const orig = new Map(OptionSettings.parse(st.original).items.map((i) => [i.key, i.value]));
  v.form.replaceChildren();
  const rows = [];
  const refresh = () => {
    const needle = v.filter.value.trim().toLowerCase();
    let changed = 0, bad = 0;
    rows.forEach((r) => {
      const item = model.items[r.index];
      const isChanged = orig.get(item.key) !== item.value;
      r.el.classList.toggle("changed", isChanged);
      if (isChanged) changed++;
      if (r.el.classList.contains("invalid")) bad++;
      const hit = !needle || item.key.toLowerCase().includes(needle) || r.labelText.toLowerCase().includes(needle) ||
        (r.hint && r.hint.help.toLowerCase().includes(needle));
      if (r.reset) r.reset.hidden = !r.hint || OptionSettings.sameValue(item.value, r.hint.def);
      r.el.hidden = !hit || (v.only.checked && !isChanged);
    });
    v.count.textContent = changed ? `${changed} changed` : "";
    const syntax = card.querySelector(".files-syntax");
    syntax.textContent = bad ? `${bad} field(s) are not valid numbers. The game may refuse to start with them.` : "";
    syntax.hidden = !bad;
  };
  const write = (r, value) => {
    model.items[r.index].value = value;
    v.text.value = OptionSettings.expandModel(model);
    refresh();
  };
  model.items.forEach((item, index) => {
    const kind = OptionSettings.kind(item.value);
    const labelText = OptionSettings.label(item.key);
    const el = document.createElement("div");
    el.className = `files-row ${kind}`;
    const id = `fs-${card.dataset.id}-${index}`;
    const lab = document.createElement("label");
    lab.htmlFor = id;
    lab.textContent = labelText;
    const key = document.createElement("span");
    key.className = "files-key";
    key.textContent = item.key;
    const hint = typeof PalworldHints !== "undefined" ? PalworldHints.get(item.key) : null;
    const r = { el, index, labelText, hint };
    let input;
    let note = null, reset = null;
    if (hint) {
      note = document.createElement("span");
      note.className = "files-help";
      note.textContent = hint.help;
      const def = document.createElement("span");
      def.className = "files-default";
      def.textContent = ` Default: ${hint.def === "" ? "(empty)" : hint.def}`;
      note.append(def);
      reset = document.createElement("button");
      reset.type = "button";
      reset.className = "files-reset";
      reset.textContent = "Reset";
      reset.title = `Put back the default (${hint.def === "" ? "empty" : hint.def})`;
      reset.setAttribute("aria-label", `Reset ${labelText} to its default`);
      r.reset = reset;
    }
    if (kind === "bool") {
      input = document.createElement("input");
      input.type = "checkbox";
      input.checked = /^true$/i.test(item.value);
      input.addEventListener("change", () => write(r, OptionSettings.boolText(item.value, input.checked)));
      const text = document.createElement("span");
      text.className = "files-rowtext";
      text.append(lab, key);
      if (note) text.append(note);
      if (reset) text.append(reset);
      el.append(text, input);
      if (hint) reset.addEventListener("click", () => {
        input.checked = /^true$/i.test(hint.def);
        write(r, OptionSettings.boolText(item.value, input.checked));
      });
    } else {
      input = document.createElement("input");
      input.type = "text";
      input.autocomplete = "off";
      input.spellcheck = false;
      if (kind === "number") input.inputMode = "decimal";
      input.value = kind === "string" ? item.value.slice(1, -1) : item.value;
      input.addEventListener("input", () => {
        const val = input.value;
        let next = val;
        let bad = false;
        if (kind === "number") bad = OptionSettings.kind(val) !== "number";
        else if (kind === "string") { bad = val.includes('"'); next = `"${val}"`; }
        el.classList.toggle("invalid", bad);
        write(r, next);
      });
      el.append(lab, input, key);
      if (note) el.append(note);
      if (reset) el.append(reset);
      if (hint) reset.addEventListener("click", () => {
        const dk = OptionSettings.kind(hint.def);
        input.value = dk === "string" ? hint.def.slice(1, -1) : hint.def;
        el.classList.remove("invalid");
        write(r, hint.def);
      });
    }
    input.id = id;
    rows.push(r);
    v.form.appendChild(el);
  });
  v.filter.oninput = refresh;
  v.only.onchange = refresh;
  refresh();
}

// Windrose's WorldDescription.json as a form. Unlike the OptionSettings form, the text view is the file itself:
// each change replaces just that one value in it (worlddescription.js), so nothing else in the file moves.
function renderWorldForm(card, st, model) {
  const v = optionsView(card);
  const WD = WorldDescription;
  const orig = new Map(WD.parse(st.original).items.map((i) => [i.id, i.value]));
  let cur = model;
  const find = (id) => cur.items.find((i) => i.id === id);
  v.form.replaceChildren();
  const rows = [];
  const unquote = (lit) => (/^".*"$/.test(lit) ? JSON.parse(lit) : lit);
  const defText = (r) => (r.kind === "tag" ? unquote(r.hint.def).split(".").pop() : r.hint.def);
  const refresh = () => {
    const needle = v.filter.value.trim().toLowerCase();
    let changed = 0, valuesChanged = 0, bad = 0, range = 0;
    rows.forEach((r) => {
      const item = find(r.id);
      const isChanged = !WD.sameValue(orig.get(r.id), item.value);
      r.el.classList.toggle("changed", isChanged);
      if (isChanged) { changed++; if (r.kind !== "preset") valuesChanged++; }
      if (r.el.classList.contains("invalid")) bad++;
      if (r.el.classList.contains("range")) range++;
      const hit = !needle || r.name.toLowerCase().includes(needle) || r.labelText.toLowerCase().includes(needle) ||
        (r.hint && r.hint.help.toLowerCase().includes(needle));
      if (r.reset) r.reset.hidden = !r.hint || WD.sameValue(item.value, r.hint.def);
      r.el.hidden = !hit || (v.only.checked && !isChanged);
    });
    v.count.textContent = changed ? `${changed} changed` : "";
    const notes = [];
    if (bad) notes.push(`${bad} field(s) are not valid numbers, so that change was not applied.`);
    if (range) notes.push(`${range} value(s) are outside the range the game documents. It may reject them.`);
    const preset = find("preset");
    if (valuesChanged && preset && unquote(preset.value) !== "Custom") {
      notes.push(`The preset is ${unquote(preset.value)}. The game turns it into Custom on its next start if any value differs from the preset; set it to Custom to keep your values.`);
    }
    const syntax = card.querySelector(".files-syntax");
    syntax.textContent = notes.join(" ");
    syntax.hidden = notes.length === 0;
  };
  const write = (r, literal) => {
    v.text.value = WD.set(v.text.value, find(r.id), literal);
    cur = WD.parse(v.text.value);
    refresh();
  };
  model.items.forEach((item, index) => {
    const hint = item.kind === "preset" ? null : WindroseHints.get(item.name);
    const labelText = item.kind === "preset" ? "Difficulty preset" : hint ? hint.label : WD.label(item.name);
    const el = document.createElement("div");
    el.className = `files-row ${item.kind === "tag" ? "choice" : item.kind}`; // not "tag": the stylesheet has a badge class of that name
    const id = `fs-${card.dataset.id}-${index}`;
    const lab = document.createElement("label");
    lab.htmlFor = id;
    lab.textContent = labelText;
    const key = document.createElement("span");
    key.className = "files-key";
    key.textContent = item.name;
    const r = { el, id: item.id, kind: item.kind, name: item.name, labelText, hint };
    let note = null, reset = null;
    const helpText = item.kind === "preset" ? "Easy, Medium or Hard, or Custom to use the values below." : hint ? hint.help : "";
    if (helpText || hint) {
      note = document.createElement("span");
      note.className = "files-help";
      note.textContent = helpText;
      if (hint) {
        const def = document.createElement("span");
        def.className = "files-default";
        def.textContent = ` Default: ${defText(r)}`;
        note.append(def);
        reset = document.createElement("button");
        reset.type = "button";
        reset.className = "files-reset";
        reset.textContent = "Reset";
        reset.title = `Put back the default (${defText(r)})`;
        reset.setAttribute("aria-label", `Reset ${labelText} to its default`);
        r.reset = reset;
      }
    }
    let input;
    // A drop-down for the preset and for a tag with known choices: the choices plus the current value if unknown.
    const select = (choices, current, toLiteral) => {
      input = document.createElement("select");
      const list = choices.includes(current) ? choices : [current, ...choices];
      list.forEach((c) => { const o = document.createElement("option"); o.value = c; o.textContent = c; input.appendChild(o); });
      input.value = current;
      input.addEventListener("change", () => write(r, toLiteral(input.value)));
      return input;
    };
    if (item.kind === "bool") {
      input = document.createElement("input");
      input.type = "checkbox";
      input.checked = item.value === "true";
      input.addEventListener("change", () => write(r, input.checked ? "true" : "false"));
      const text = document.createElement("span");
      text.className = "files-rowtext";
      text.append(lab, key);
      if (note) text.append(note);
      if (reset) text.append(reset);
      el.append(text, input);
      if (reset) reset.addEventListener("click", () => { input.checked = hint.def === "true"; write(r, hint.def); });
    } else {
      if (item.kind === "preset") select(WindroseHints.PRESETS, unquote(item.value), WD.quote);
      else if (item.kind === "tag" && hint && hint.options) {
        const base = WD.PREFIX + item.name + ".";
        const cur0 = unquote(item.value);
        select(hint.options.map((o) => base + o), cur0, WD.quote);
        // show only the last word, keeping the full tag as the value
        [...input.options].forEach((o) => { o.textContent = o.value.startsWith(base) ? o.value.slice(base.length) : o.value; });
      } else {
        input = document.createElement("input");
        input.type = "text";
        input.autocomplete = "off";
        input.spellcheck = false;
        if (item.kind === "number") input.inputMode = "decimal";
        input.value = item.kind === "tag" ? unquote(item.value) : item.value;
        input.addEventListener("input", () => {
          const val = input.value.trim();
          if (item.kind === "number") {
            const ok = WD.isNumber(val);
            el.classList.toggle("invalid", !ok);
            const n = Number(val);
            el.classList.toggle("range", ok && !!hint && ((hint.min !== undefined && n < hint.min) || (hint.max !== undefined && n > hint.max)));
            if (ok) write(r, val); else refresh();
          } else write(r, WD.quote(input.value));
        });
      }
      el.append(lab, input, key);
      if (note) el.append(note);
      if (reset) el.append(reset);
      if (reset) reset.addEventListener("click", () => {
        if (input.tagName === "SELECT") input.value = unquote(hint.def);
        else input.value = item.kind === "tag" ? unquote(hint.def) : hint.def;
        el.classList.remove("invalid", "range");
        write(r, hint.def);
      });
    }
    input.id = id;
    rows.push(r);
    v.form.appendChild(el);
  });
  v.filter.oninput = refresh;
  v.only.onchange = refresh;
  refresh();
}

function setupOptionsView(card, st, parsed) {
  const v = optionsView(card);
  v.bar.hidden = !parsed;
  v.form.hidden = true;
  v.form.replaceChildren();
  v.text.hidden = false;
  v.filter.value = "";
  v.only.checked = false;
  v.count.textContent = "";
  if (!parsed) { st.mode = "text"; return; }
  v.formBtn.onclick = () => setOptionsMode(card, st, "form");
  v.textBtn.onclick = () => setOptionsMode(card, st, "text");
  setOptionsMode(card, st, "form");
}

async function loadFiles(id) {
  const card = cardFor(id);
  const pick = card.querySelector(".files-pick");
  card.querySelector(".files-editor").hidden = true;
  card.querySelector(".files-needs").hidden = true;
  filesDocs(card, null);
  pick.replaceChildren();
  let data;
  try {
    const res = await fetch(`/api/games/${encodeURIComponent(id)}/files`);
    if (!res.ok) { filesNote(card, await errorText(res)); return; }
    data = await res.json();
  } catch (err) { filesNote(card, "Could not load the file list."); return; }
  filesState[id] = { files: data.files };
  const anyStopped = data.files.some((f) => f.when_stopped);
  if (!data.running && !anyStopped) filesNote(card, "Start the game to edit its files: they are read and written inside its container.");
  else if (!data.running) filesNote(card, "The game is stopped. Files it keeps in its data folders can be edited now; the rest need it running.");
  else filesNote(card, "Pick a file.");
  data.files.forEach((f) => {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "btn btn-ghost";
    b.textContent = f.label;
    b.title = f.path;
    if (!data.running && !f.when_stopped) { b.disabled = true; b.title = `${f.path}: start the game to edit this file`; }
    b.setAttribute("aria-pressed", "false");
    b.addEventListener("click", () => {
      pick.querySelectorAll("button").forEach((x) => x.setAttribute("aria-pressed", String(x === b)));
      openFile(id, f);
    });
    pick.appendChild(b);
  });
  if (data.files.length === 1) pick.querySelector("button").click();
}

const openingFile = {}; // game id -> file id being opened; an older answer is dropped
// filesNeeds checks a file's "requires" (option=value) against the game's saved options. When they differ, an edit
// would be thrown away on the next start, so the Files tab says so and offers to set the option and recreate the game.
async function filesNeeds(id, card, f) {
  const box = card.querySelector(".files-needs");
  box.hidden = true;
  if (!f.requires) return;
  const [key, want] = f.requires.split("=");
  let g;
  try {
    const res = await callAPI("/api/managed/games");
    if (!res.ok) return;
    g = (await res.json()).find((x) => x.id === id);
  } catch (err) { return; }
  if (!g || (g.options || {})[key] === want) return;
  card.querySelector(".files-needs-text").textContent =
    "Edits to this file are lost: the game rewrites it from its settings form every time it starts. Turn on hand editing for them to last.";
  const btn = card.querySelector(".files-needs-btn");
  btn.textContent = "Turn on and recreate";
  btn.disabled = false;
  btn.onclick = async () => {
    btn.disabled = true;
    try {
      const req = { id: g.id, module: g.module, display_name: g.display_name || "", connect_address: g.connect_address || "",
        options: { ...(g.options || {}), [key]: want }, secrets: {} };
      const res = await callAPI(`/api/managed/games/${encodeURIComponent(id)}`, { method: "PUT", body: JSON.stringify(req) });
      if (!(await checkOK(res, "Recreate"))) { btn.disabled = false; return; }
      toast("Recreating the game with hand editing on. Reload the file when it is back.", "info");
      box.hidden = true;
    } catch (err) { btn.disabled = false; toast("Could not reach the server. Check the connection and try again.", "error"); }
  };
  box.hidden = false;
}

async function openFile(id, f) {
  openingFile[id] = f.id;
  const card = cardFor(id);
  const editor = card.querySelector(".files-editor");
  const text = card.querySelector(".files-text");
  const st = filesState[id];
  editor.hidden = true;
  filesDocs(card, f);
  filesNeeds(id, card, f);
  filesNote(card, "Loading…");
  let data;
  try {
    const res = await fetch(`/api/games/${encodeURIComponent(id)}/files/${encodeURIComponent(f.id)}`);
    if (!res.ok) { filesNote(card, await errorText(res)); return; }
    data = await res.json();
  } catch (err) { filesNote(card, "Could not read the file."); return; }
  if (openingFile[id] !== f.id) return; // another file was picked while this one loaded
  // A textarea turns CRLF into LF, so a file the game wrote with CRLF (Windrose's) is edited as LF and written back
  // with CRLF; otherwise every line would count as changed and a save would change the file's line endings.
  st.crlf = usesCRLF(data.content);
  data.content = fromDisk(data.content, st.crlf);
  const parsed = typeof OptionSettings !== "undefined" ? OptionSettings.parse(data.content) : null;
  const world = !parsed && typeof WorldDescription !== "undefined" ? WorldDescription.parse(data.content) : null;
  st.form = parsed ? "options" : world ? "world" : null;
  st.file = f; st.sha256 = data.sha256; st.options = !!parsed;
  st.original = parsed ? OptionSettings.expandModel(parsed) : data.content;
  text.value = st.original;
  editor.hidden = false;
  const hints = [f.path];
  if (f.stop_first) hints.push(f.when_stopped ? "The game rewrites this file when it stops: edit it while the game is stopped." : "The game rewrites this file when it stops, so an edit made now may be lost.");
  if (f.restart === "required") hints.push("Changes take effect after the game restarts.");
  else if (f.restart && f.restart !== "none") hints.push(f.restart);
  filesNote(card, hints.join(" · "));
  card.querySelector(".files-reload").onclick = () => openFile(id, f);
  card.querySelector(".files-save").onclick = () => saveFile(id, card);
  const sr = card.querySelector(".files-save-restart");
  sr.hidden = f.restart !== "required" || isOffline(card);
  sr.onclick = () => saveFile(id, card, true);
  const syntax = card.querySelector(".files-syntax");
  const isJSON = /\.json$/i.test(f.path);
  const check = () => {
    let msg = "";
    if (isJSON && text.value.trim()) { try { JSON.parse(text.value); } catch (err) { msg = `This is not valid JSON yet: ${err.message}`; } }
    syntax.textContent = msg;
    syntax.hidden = !msg;
  };
  text.oninput = check;
  check();
  setupOptionsView(card, st, parsed || world);
  await loadVersions(id, card, f);
}

async function loadVersions(id, card, f) {
  const sel = card.querySelector(".files-versions");
  sel.replaceChildren();
  try {
    const res = await fetch(`/api/games/${encodeURIComponent(id)}/files/${encodeURIComponent(f.id)}/history`);
    if (!res.ok) return;
    (await res.json()).versions.forEach((v) => {
      const o = document.createElement("option");
      o.value = v.id;
      o.textContent = `${new Date(v.time).toLocaleString()} (${v.bytes} B)`;
      sel.appendChild(o);
    });
  } catch (err) { return; }
  card.querySelector(".files-load-version").onclick = async () => {
    if (!sel.value) return;
    const res = await fetch(`/api/games/${encodeURIComponent(id)}/files/${encodeURIComponent(f.id)}/history/${encodeURIComponent(sel.value)}`);
    if (!res.ok) { toast(await errorText(res), "error"); return; }
    const st = filesState[id];
    const content = fromDisk((await res.json()).content, st.crlf);
    card.querySelector(".files-text").value = st.options ? OptionSettings.expand(content) : content;
    if (st.form && st.mode === "form") setOptionsMode(card, st, "form");
    toast("Loaded into the editor. Press Save to apply it.", "info");
  };
}

// Wait (up to a few minutes) for the card's status to become `want`; the live stream keeps dataset.status current.
async function waitForStatus(card, want, ms) {
  const end = Date.now() + ms;
  while (Date.now() < end) {
    if (card.dataset.status === want) return true;
    await new Promise((r) => setTimeout(r, 1000));
  }
  return false;
}

async function saveFile(id, card, restart) {
  const st = filesState[id];
  const text = card.querySelector(".files-text");
  const f = st.file;
  const d = lineDiff(st.original, text.value);
  if (d.added === 0 && d.removed === 0) { toast("Nothing changed.", "info"); return; }
  const name = card.dataset.name;
  const password = await confirmAction({
    title: restart ? `Save ${f.label} and restart ${name}?` : `Save ${f.label} on ${name}?`,
    message: (restart ? `${name} stops (it is saved first) and starts again, so anyone playing is disconnected. ` : "") + `${d.added} line(s) added or changed, ${d.removed} removed or changed. The old version is kept so you can load it again. Enter your password to confirm.`,
    confirmLabel: restart ? "Save and restart" : "Save",
    eyebrow: "Files",
    askPassword: true,
  });
  if (!password) return;
  const btn = card.querySelector(".files-save");
  btn.disabled = true;
  try {
    const res = await callAPI(`/api/games/${encodeURIComponent(id)}/files/${encodeURIComponent(f.id)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ content: toDisk(st.options ? OptionSettings.collapse(text.value) : text.value, st.crlf), base_sha256: st.sha256, password }),
    });
    if (!res.ok) { toast(await errorText(res), "error"); return; }
    const out = await res.json();
    if (!restart) toast(out.restart === "required" ? `${f.label} saved. Restart ${name} to apply it.` : `${f.label} saved.`, "info");
    await openFile(id, f);
    if (restart) {
      toast(`${f.label} saved. Restarting ${name}…`, "info");
      const stop = await callAPI(`/api/games/${encodeURIComponent(id)}/stop`, { method: "POST" });
      if (!stop.ok) { toast(await errorText(stop, "Stop"), "error"); return; }
      if (!(await waitForStatus(card, "offline", 180000))) { toast(`${name} is taking a while to stop. Start it yourself when it has.`, "info"); return; }
      await checkOK(await callAPI(`/api/games/${encodeURIComponent(id)}/start`, { method: "POST" }), "Start");
    }
  } finally { btn.disabled = false; }
}
