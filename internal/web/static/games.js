// Games page: fleet, catalogue, one-page setup form with a live summary, and an install progress view.
// callAPI, errorText, toast and confirmAction come from api.js.
const $ = (id) => document.getElementById(id);
const el = (tag, cls, text) => {
  const n = document.createElement(tag);
  if (cls) n.className = cls;
  if (text !== undefined) n.textContent = text;
  return n;
};

// ---------- tabs: Your fleet / Add a game / Game modules ----------
const TABS = ["fleet", "add", "modules"];
function showTab(name) {
  if (!TABS.includes(name) || $(`tab-${name}`).hidden) name = "fleet";
  TABS.forEach((t) => {
    $(`tab-${t}`).setAttribute("aria-selected", String(t === name));
    $(`panel-${t}`).hidden = t !== name;
  });
}
document.querySelectorAll(".page-tab").forEach((b) => {
  b.addEventListener("click", () => showTab(b.dataset.tab));
  b.addEventListener("keydown", (e) => { // arrow keys move between the visible tabs
    if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
    const tabs = [...document.querySelectorAll(".page-tab")].filter((t) => !t.hidden);
    const next = tabs[(tabs.indexOf(b) + (e.key === "ArrowRight" ? 1 : tabs.length - 1)) % tabs.length];
    next.focus();
    showTab(next.dataset.tab);
  });
});

const form = $("setup");
let modules = [];
let games = [];
let selected = null; // module id
let editing = null; // game id while editing
let copying = null; // game id whose settings a new profile starts from
let idTouched = false;
let previewTimer = null;
let previewSeq = 0;
let fitOK = false;
let installId = null;
let pollTimer = null;
let seenInstalling = {};
const pendingImage = {}; // game id -> "refresh" | "rollback", reported once the game settles

const moduleById = (id) => modules.find((m) => m.id === id);
const showError = (msg) => { $("form-error").textContent = msg; $("form-error").hidden = !msg; };
const slug = (s) => s.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").replace(/^[^a-z]+/, "").slice(0, 31);

// ---------- fleet ----------
const ACCENT_RE = /^#[0-9a-f]{6}$/i;
const shortDigest = (d) => (d || "").replace(/^sha256:/, "").slice(0, 12);

// The image line of a card: the tag it follows and the exact image (digest) it runs.
function imageLine(g) {
  const p = el("p", "fleet-image");
  if (g.image) p.append(el("span", "fleet-image-tag", g.image));
  if (g.digest) {
    const d = el("code", "fleet-digest", shortDigest(g.digest));
    d.title = g.digest;
    p.append(d);
  } else if (g.state !== "installing") {
    p.append(el("span", "fleet-image-note", "not pinned yet: Update image pins it"));
  }
  if (g.update_available) {
    const n = el("span", "fleet-image-note", `new version available (${shortDigest(g.latest_digest)}): Update image`);
    n.title = `The registry's ${g.image || "tag"} now points to ${g.latest_digest}${g.update_checked_at ? ", checked " + g.update_checked_at : ""}.`;
    p.append(n);
  }
  return p;
}

// generatedLine lists the passwords and codes the panel made up for a game, so they can be passed to players.
function generatedLine(g) {
  const gen = g.generated || {};
  const keys = Object.keys(gen);
  if (!keys.length) return null;
  const m = moduleById(g.module);
  const p = el("p", "fleet-image");
  keys.forEach((k) => {
    const o = ((m && m.options) || []).find((x) => x.key === k);
    p.append(el("span", "fleet-image-tag", `${(o && o.label) || k}: `), el("code", "fleet-digest", gen[k]));
  });
  p.title = "Made up when the game was added. Edit the game to set your own.";
  return p;
}

// reportImage tells the outcome of an Update image or Roll back once the game has settled.
function reportImage(g) {
  const kind = pendingImage[g.id];
  if (!kind || g.state === "installing") return;
  delete pendingImage[g.id];
  const name = g.display_name || g.id;
  if (g.state === "failed") { toast(`${name}: ${g.error || "the image change failed"}`, "error"); return; }
  if (kind === "retry") toast(`${name} installed.`, "ok");
  else if (kind === "repair") toast(`${name} is back: start it when you are ready.`, "ok");
  else if (kind === "rollback") toast(`${name} rolled back to ${shortDigest(g.digest)}.`, "ok");
  else if (g.refresh === "up_to_date") toast(`${name} is already up to date.`, "info");
  else toast(`${name} updated${g.digest ? " to " + shortDigest(g.digest) : ""}.`, "ok");
}

function stateBadge(state) {
  const b = el("span", "status status-" + (state === "ready" ? "online" : state === "failed" ? "unknown" : "starting"));
  b.append(el("i", "beacon"), el("span", "status-text", state === "installing" ? "installing…" : state));
  return b;
}

function fleetCard(title, sub, badge) {
  const c = el("article", "fleet-card");
  const head = el("div", "fleet-head");
  head.append(el("div", "emblem", (title[0] || "?").toUpperCase()));
  const t = el("div", "fleet-title");
  t.append(el("h3", "", title), el("p", "fleet-sub", sub));
  head.append(t);
  if (badge) head.append(badge);
  c.append(head);
  return c;
}

function renderFleet(configured) {
  const root = $("fleet");
  root.replaceChildren();
  games.forEach((g) => {
    const m = moduleById(g.module);
    const c = fleetCard(g.display_name || g.id, [m ? m.name : g.module, g.connect_address].filter(Boolean).join(" · "), stateBadge(g.state));
    if (m && ACCENT_RE.test(m.accent || "")) c.style.setProperty("--vessel", m.accent); // the same colour as its dashboard card
    c.append(imageLine(g));
    const gl = generatedLine(g);
    if (gl) c.append(gl);
    if (g.state === "failed" && g.error) c.append(el("p", "settings-error", g.error.slice(-300)));
    if (g.container_missing) c.append(el("p", "settings-error", "This game's container is missing from the host (deleted?). Its settings and data are intact: press Download and recreate to pull the image again and bring it back, then start it as usual."));
    const row = el("div", "fleet-actions");
    const busy = g.state === "installing";
    const dup = el("button", "btn btn-ghost", "Make a copy");
    dup.type = "button"; dup.disabled = busy;
    dup.title = "A new game with these settings: its own name, folder and port";
    dup.addEventListener("click", () => startCopy(g));
    const edit = el("button", "btn btn-ghost", "Settings");
    edit.type = "button"; edit.disabled = busy;
    edit.addEventListener("click", () => startEdit(g));
    const failed = g.state === "failed";
    const upd = el("button", failed || g.update_available ? "btn btn-primary" : "btn btn-ghost", failed ? "Retry install" : "Update image");
    upd.type = "button"; upd.disabled = busy;
    upd.addEventListener("click", async () => {
      const name = g.display_name || g.id;
      const ok = await confirmAction({
        eyebrow: "Refit",
        title: failed ? `Retry ${name}?` : `Update ${name}?`,
        message: failed
          ? `The last install did not finish${g.error ? " (" + g.error.slice(-160) + ")" : ""}. This runs it again from the saved settings: it pulls ${g.image || "the image"} and creates the container. Fix the cause first (for example the host policy.yaml, then restart the guard).`
          : `This pulls ${g.image || "the image"} again. If it points to a new image, the container is recreated on it (the game must be stopped; the data folder is kept) and the current image is kept for Roll back. If nothing changed, the container is left alone.`,
        confirmLabel: failed ? "Retry install" : "Update image",
      });
      if (!ok) return;
      upd.disabled = true;
      const res = await callAPI(`/api/managed/games/${encodeURIComponent(g.id)}/refresh`, { method: "POST" });
      if (!res.ok) toast(await errorText(res, "Update"), "error");
      else { pendingImage[g.id] = failed ? "retry" : "refresh"; toast(`${name}: checking for a new image…`, "info"); }
      await loadGames();
    });
    const fix = el("button", "btn btn-primary", "Download and recreate");
    fix.type = "button"; fix.hidden = !g.container_missing; fix.disabled = busy;
    fix.title = "The container was deleted from the host. This pulls the image again if needed and recreates it from the saved settings.";
    fix.addEventListener("click", async () => {
      const name = g.display_name || g.id;
      fix.disabled = true;
      const res = await callAPI(`/api/managed/games/${encodeURIComponent(g.id)}/repair`, { method: "POST" });
      if (!res.ok) { toast(await errorText(res, "Recreate"), "error"); fix.disabled = false; return; }
      pendingImage[g.id] = "repair";
      toast(`${name}: downloading the image and recreating the container…`, "info");
      await loadGames();
    });
    const back = el("button", "btn btn-ghost", "Roll back");
    back.type = "button"; back.disabled = busy;
    back.hidden = !g.previous_digest;
    back.addEventListener("click", async () => {
      const name = g.display_name || g.id;
      const ok = await confirmAction({
        eyebrow: "Roll back",
        title: `Roll ${name} back?`,
        message: `The container is recreated on the image it ran before (${shortDigest(g.previous_digest)} instead of ${shortDigest(g.digest)}). The game must be stopped; the data folder is kept, but a world already saved by the newer version may not load in the older one. Rolling back again returns to the current image.`,
        confirmLabel: "Roll back",
      });
      if (!ok) return;
      back.disabled = true;
      const res = await callAPI(`/api/managed/games/${encodeURIComponent(g.id)}/rollback`, { method: "POST" });
      if (!res.ok) { toast(await errorText(res, "Roll back"), "error"); back.disabled = false; return; }
      pendingImage[g.id] = "rollback";
      toast(`${name}: rolling back…`, "info");
      await loadGames();
    });
    const del = el("button", "btn btn-danger", "Disable");
    del.type = "button"; del.disabled = busy;
    del.addEventListener("click", async () => {
      const name = g.display_name || g.id;
      const ok = await confirmAction({
        eyebrow: "Decommission",
        title: `Disable ${name}?`,
        message: "The container is removed and the game leaves the dashboard. Its data folders and backups are kept, so it can be enabled again later. To delete them too, use \u201cDisable and delete…\u201d.",
        confirmLabel: "Disable",
        danger: true,
      });
      if (!ok) return;
      del.disabled = true;
      const res = await callAPI(`/api/managed/games/${encodeURIComponent(g.id)}`, { method: "DELETE" });
      if (!res.ok) { toast(await errorText(res, "Disable"), "error"); del.disabled = false; return; }
      toast(`${name} disabled.`, "ok");
      await loadGames();
    });
    const wipe = el("button", "btn btn-danger", "Disable and delete…");
    wipe.type = "button"; wipe.disabled = busy;
    const form = el("div", "wipe-form");
    form.hidden = true;
    wipe.addEventListener("click", () => { form.hidden = !form.hidden; });
    buildWipeForm(form, g, wipe);
    // The everyday actions stay on the card; the rare or destructive ones go in the ⋯ menu.
    const menu = el("details", "card-menu");
    const mtoggle = el("summary", "btn btn-ghost", "\u22EF");
    mtoggle.setAttribute("aria-label", `More actions for ${g.display_name || g.id}`);
    const mlist = el("div", "menu-list");
    [dup, back, del, wipe].forEach((b) => { b.classList.add("menu-item"); mlist.append(b); });
    mlist.addEventListener("click", () => { menu.open = false; });
    menu.append(mtoggle, mlist);
    row.append(fix, edit, upd, menu);
    c.append(row, form);
    root.append(c);
  });
  configured.forEach((g) => {
    const c = fleetCard(g.display_name || g.id, [g.container, g.connect || g.connect_address].filter(Boolean).join(" · "),
      el("span", "tag", "set in files"));
    root.append(c);
  });
  if (!root.children.length) {
    const empty = el("div", "fleet-empty");
    const go = el("button", "btn btn-primary", "Add your first game");
    go.type = "button";
    go.addEventListener("click", () => showTab("add"));
    empty.append(el("p", "", "No games here yet."), go);
    root.append(empty);
  }
}

async function loadGames() {
  let gr, cr;
  try {
    [gr, cr] = await Promise.all([callAPI("/api/managed/games"), callAPI("/api/managed/configured")]);
  } catch (err) {
    return; // transient; the install poll (if any) retries
  }
  if (gr.status === 401) { window.location.href = "/login"; return; }
  if (gr.ok) games = await gr.json();
  const configured = cr.ok ? await cr.json() : [];
  // A game that was installing and is now ready or failed finishes the progress view.
  games.forEach((g) => {
    if (g.state === "installing") seenInstalling[g.id] = true;
    reportImage(g);
  });
  renderFleet(configured);
  $("fleet-count").textContent = games.length + configured.length || "";
  if (installId) updateProgress();
  if (games.some((g) => g.state === "installing")) schedulePoll(); else stopPoll();
}

const schedulePoll = () => { if (!pollTimer) pollTimer = setInterval(loadGames, 2000); };
const stopPoll = () => { clearInterval(pollTimer); pollTimer = null; };

// ---------- catalogue ----------
function renderCatalogue() {
  const root = $("catalogue");
  root.replaceChildren();
  modules.forEach((m) => {
    const b = el("button", "pick");
    b.type = "button";
    b.id = `module-${m.id}`;
    b.setAttribute("role", "radio");
    b.setAttribute("aria-checked", String(m.id === selected));
    b.dataset.module = m.id;
    const blocked = m.fits === false;
    b.append(el("span", "pick-name", m.name || m.id));
    if (m.description) b.append(el("span", "pick-desc", m.description));
    const meta = [m.image, (m.ports || []).join(", ")].filter(Boolean).join(" · ");
    if (meta) b.append(el("span", "pick-meta", meta));
    if (m.fits !== undefined && m.fits !== null) {
      b.append(el("span", "pick-badge " + (m.fits ? "ok" : "no"), m.fits ? "Allowed by policy" : m.needs_exception ? "Needs a policy exception" : m.bundled && !m.allowed ? "Switch it on below to use it" : "Not allowed by policy"));
    }
    const added = games.filter((g) => g.module === m.id).length;
    if (added) b.append(el("span", "pick-meta", `Already in your fleet${added > 1 ? ` (${added})` : ""}. You can add another copy.`));
    if (m.fits && m.fit_id) b.append(el("span", "pick-meta", `Use an id the policy allows, such as ${m.fit_id}.`));
    if (blocked && m.reason) b.append(el("span", "pick-reason", m.reason));
    b.addEventListener("click", () => choose(m.id));
    const wrap = el("div", "pick-wrap");
    if (ACCENT_RE.test(m.accent || "")) wrap.style.setProperty("--vessel", m.accent);
    b.prepend(el("span", "pick-mark", (m.name || m.id)[0].toUpperCase()));
    wrap.append(b, defaultsBar(m), allowBar(m));
    root.append(wrap);
  });
}

// "Add with defaults": one click sets the game up with its standard ports, its own folder and every password made up,
// so nothing has to be typed. Offered only where the policy already admits a game from the module.
function defaultsBar(m) {
  const bar = el("div", "defaults-bar");
  if (m.fits !== true || editing || copying) return bar;
  const btn = el("button", "btn btn-primary", "Add with defaults");
  btn.type = "button";
  btn.id = `defaults-${m.id}`;
  btn.addEventListener("click", () => useDefaults(m, btn));
  bar.append(btn, el("span", "allow-note", "Standard ports, passwords made up for you. You can change settings afterwards."));
  return bar;
}

async function useDefaults(m, btn) {
  if (editing || copying) return;
  btn.disabled = true;
  const req = { id: m.fit_id || m.id, module: m.id, display_name: m.name || m.id, options: {}, secrets: {} };
  const res = await callAPI("/api/managed/games", { method: "POST", body: JSON.stringify(req) });
  if (!res.ok) { toast(await errorText(res), "error"); btn.disabled = false; return; }
  generated = madeUpLine((await res.json().catch(() => ({}))).generated);
  installId = req.id;
  seenInstalling[req.id] = true;
  showProgress(`Setting up ${req.display_name}…`);
  await loadGames();
}

// madeUpLine tells the admin the passwords and codes the panel generated, once.
function madeUpLine(made) {
  const lines = Object.entries(made || {}).map(([k, v]) => `${k}: ${v}`);
  return lines.length ? `Made up for you (shown once, write it down): ${lines.join(", ")}` : "";
}

// Under each card: the ports the game publishes and why, and the switch that lets the guard accept them.
function allowBar(m) {
  const bar = el("div", "allow-bar");
  if ((m.port_notes || []).length) {
    const ul = el("ul", "port-notes");
    m.port_notes.forEach((p) => {
      const li = el("li");
      li.append(el("code", "", p.port), document.createTextNode(p.why ? " " + p.why : ""));
      ul.append(li);
    });
    bar.append(ul);
  }
  if (!m.bundled && !m.gated) {
    if (m.ports && m.ports.length) bar.append(el("p", "allow-note", "Its ports are allowed in policy.yaml on the host."));
    return bar;
  }
  const label = el("label", "allow-switch");
  const box = document.createElement("input");
  box.type = "checkbox";
  box.checked = !!m.allowed;
  box.setAttribute("role", "switch");
  label.append(box, el("span", "", m.allowed ? "Allowed: the guard accepts this game's ports" : "Not allowed yet: switch on to let the guard accept this game"));
  bar.append(label);
  const ask = el("form", "allow-ask");
  ask.hidden = true;
  ask.autocomplete = "off";
  const pw = document.createElement("input");
  pw.type = "password";
  pw.placeholder = "Your password";
  pw.autocomplete = "current-password";
  const ok = el("button", "btn btn-primary", "Allow");
  ok.type = "submit";
  const no = el("button", "btn btn-ghost", "Cancel");
  no.type = "button";
  const err = el("p", "settings-error");
  err.hidden = true;
  ask.append(el("p", "allow-note", m.gated ? "Switching it on lets the dashboard offer this game. Enter your password to confirm." : "Allowing a game lets the guard accept its ports. Enter your password to confirm."), pw, ok, no, err);
  bar.append(ask);
  if (m.gated) {
    const d = el("details", "allow-policy");
    d.append(el("summary", "", "Also needed in policy.yaml"));
    d.append(el("p", "allow-note", "This module was installed, so the guard does not take its image or ports from it. Add these on the host:"));
    d.append(el("pre", "", m.policy_lines || "(nothing: it needs no image or ports)"));
    bar.append(d);
  }
  const send = async (allowed, password) => {
    const res = await callAPI(`/api/managed/modules/${encodeURIComponent(m.id)}/allow`, { method: "PUT", body: JSON.stringify({ allowed, password }) });
    if (!res.ok) return errorText(res);
    return "";
  };
  box.addEventListener("change", async () => {
    err.hidden = true;
    if (box.checked) { ask.hidden = false; pw.focus(); return; }
    ask.hidden = true;
    const msg = await send(false, "");
    if (msg) { box.checked = true; toast(msg, "error"); return; }
    await reloadModules();
  });
  no.addEventListener("click", () => { ask.hidden = true; box.checked = false; pw.value = ""; });
  ask.addEventListener("submit", async (e) => {
    e.preventDefault();
    const msg = await send(true, pw.value);
    pw.value = "";
    if (msg) { err.textContent = msg; err.hidden = false; return; }
    toast(`${m.name || m.id} allowed.`, "ok");
    await reloadModules();
  });
  return bar;
}

async function reloadModules() {
  const res = await callAPI("/api/managed/modules");
  if (res.ok) { modules = await res.json(); renderCatalogue(); if (selected && !editing) schedulePreview(); }
}

function choose(id) {
  if (editing || copying) return;
  selected = id;
  renderCatalogue();
  form.elements.connect_address.value = "";
  buildForm();
  form.hidden = false;
  showTab("add");
  $("progress").hidden = true;
  schedulePreview();
  $("setup").scrollIntoView({ behavior: "smooth", block: "nearest" });
  form.elements.display_name.focus();
}

// ---------- form ----------
// A module option whose default is true or false is a switch: shown as a tick box.
const isBool = (o) => !o.secret && !o.auto && /^(true|false)$/i.test(String(o.default || ""));

function buildForm(values = {}) {
  const m = moduleById(selected);
  $("image-field").hidden = !(m && m.needs_image);
  form.elements.image.required = !!(m && m.needs_image);
  buildVersion(m, values.tag || "");
  $("options").replaceChildren();
  $("options-more").replaceChildren();
  if (!m) return;
  // Settings that need an answer (required or secret) come first; the rest sit under "More settings".
  const opts = (m.options || []).filter((o) => o.key !== "image");
  // Passwords and codes come first (the invite code and join password matter most), then anything else required.
  // Every field has a default or is generated, so Enable works with nothing typed.
  const main = [
    ...opts.filter((o) => !o.auto && o.secret && !/_env$/.test(o.key)),
    ...opts.filter((o) => !o.auto && !o.secret && (o.required || /eula/i.test(o.key))),
  ];
  const more = opts.filter((o) => !main.includes(o));
  const addTo = (root, o) => {
    const label = el("label", "field");
    label.append(document.createTextNode(o.label || o.key));
    const input = document.createElement("input");
    input.name = "opt:" + o.key;
    if (isBool(o)) {
      // A true/false option is a tick box, not a text field. collect() reads input.checked back as "true"/"false".
      label.className = "field field-check";
      input.type = "checkbox";
      const cur = values[o.key] !== undefined ? values[o.key] : o.default;
      input.checked = String(cur).toLowerCase() === "true";
      label.replaceChildren(input, document.createTextNode(" " + (o.label || o.key)));
      root.append(label);
      return;
    }
    if (o.key === "extra_env") {
      // One NAME=value per line, not a one-line text box.
      const ta = document.createElement("textarea");
      ta.name = "opt:extra_env";
      ta.rows = 4;
      ta.spellcheck = false;
      ta.autocomplete = "off";
      ta.placeholder = "BASE_CAMP_WORKER_MAX_NUM=18\nBASE_CAMP_MAX_NUM_IN_GUILD=10";
      ta.value = values.extra_env !== undefined ? values.extra_env : "";
      label.append(ta);
      root.append(label);
      return;
    }
    input.type = o.secret ? "password" : "text";
    input.autocomplete = "off";
    input.spellcheck = false;
    if (o.secret) {
      input.placeholder = editing ? "leave empty to keep the current value" : copying ? `leave empty to use the same as ${copying}` : (o.generate ? "leave empty to make one up" : "optional (empty means none)");
    } else if (o.auto) {
      // Wiring that follows from the game itself: left empty, it is filled in automatically.
      input.value = values[o.key] !== undefined ? values[o.key] : "";
      input.placeholder = "automatic";
    } else {
      input.value = values[o.key] !== undefined ? values[o.key] : (o.default || "");
      input.required = !!o.required;
    }
    label.append(input);
    root.append(label);
  };
  main.forEach((o) => addTo($("options"), o));
  more.forEach((o) => addTo($("options-more"), o));
  // Every game has these two; they are what keeps two servers of one game apart.
  const have = new Set(opts.map((o) => o.key));
  [
    ["data_dir", "Data folder name", "automatic (one folder per game)"],
    ["ports", "Published ports (host:container/proto, comma-separated)", "automatic (the game's defaults)"],
    ["ram", "Memory the game needs (for example 6g)", "automatic (the module's figure, then the measured peak)"],
    ["extra_env", "Extra environment variables, one NAME=value per line (not for secrets; the game must be restarted)", ""],
  ].forEach(([key, label, hint]) => {
    if (have.has(key)) return;
    addTo($("options-more"), { key, label, auto: true });
    const f = form.elements["opt:" + key];
    if (f && hint) f.placeholder = hint;
  });
  const first = firstPort(m);
  $("port-field").hidden = !first; // a game on its own LAN address (Windrose) publishes no host port
  form.elements.game_port.placeholder = first ? `${first.port} (the standard port)` : "";
  $("more").hidden = false;
  $("options").hidden = !main.length;
}

// buildVersion fills the Image version choice: the default tag (latest), the image's stable release when the
// module knows one, or a specific tag typed in to hold the game on one version.
function buildVersion(m, tag) {
  const sel = form.elements.version;
  sel.replaceChildren();
  if (!m) return;
  const def = m.default_tag || "latest";
  const add = (value, text) => { const o = document.createElement("option"); o.value = value; o.textContent = text; sel.append(o); };
  add("default", def === "latest" ? "Latest (follows the newest release)" : `${def} (the module's default)`);
  if (m.stable_tag && m.stable_tag !== def) add("stable", `Stable (${m.stable_tag})`);
  add("custom", "Pin to a specific version…");
  const known = tag === "" || tag === def ? "default" : (tag === m.stable_tag ? "stable" : "custom");
  sel.value = known;
  form.elements.version_tag.value = known === "custom" ? tag : "";
  syncVersion();
}

function syncVersion() {
  const custom = form.elements.version.value === "custom";
  form.elements.version_tag.hidden = !custom;
  form.elements.version_tag.required = custom;
  $("version-help").textContent = custom
    ? "Any tag the image publishes. The game stays on it until you change it here."
    : "The container runs the exact image the tag pointed to when it was set up. Update image on the card moves it on.";
}

// chosenTag is the image tag the form asks for, or "" for the module's default.
function chosenTag(m) {
  const v = form.elements.version.value;
  if (v === "stable") return m.stable_tag || "";
  if (v === "custom") return form.elements.version_tag.value.trim();
  return "";
}

// firstPort is the module's main game port (the first it publishes), from "8211/udp" style entries.
function firstPort(m) {
  const list = portsOf(m);
  return list.length ? list[0] : null;
}

function portsOf(m) {
  return (m.ports || []).map((p) => {
    const [num, proto] = String(p).split("/");
    return { port: parseInt(num, 10), proto: proto || "udp" };
  }).filter((p) => p.port > 0);
}

// publishedPorts turns the one "Game port" the person chose into the full host:container/proto list. The
// module's other ports keep their distance from the first, so a pair like Valheim's 2456 and 2457 stays a pair.
function publishedPorts(m, chosen) {
  const list = portsOf(m);
  if (!list.length || !chosen || chosen === list[0].port) return "";
  return list.map((p) => `${chosen + (p.port - list[0].port)}:${p.port}/${p.proto}`).join(",");
}

// chosenPort reads the host port back out of a saved ports option, for the edit form.
function chosenPort(m, spec) {
  const list = portsOf(m);
  if (!spec || !list.length) return "";
  const host = parseInt(String(spec).split(",")[0].split(":").slice(-2, -1)[0] || String(spec).split(":")[0], 10);
  return host > 0 && host !== list[0].port && publishedPorts(m, host) === spec ? String(host) : "";
}

function collect() {
  const m = moduleById(selected) || { options: [] };
  const req = {
    id: form.elements.id.value.trim(),
    module: selected,
    display_name: form.elements.display_name.value.trim(),
    connect_address: form.elements.connect_address.value.trim(),
    options: {}, secrets: {},
  };
  if (copying) req.copy_from = copying;
  if (m.needs_image && form.elements.image.value.trim()) req.options.image = form.elements.image.value.trim();
  const tag = chosenTag(m);
  if (tag) req.options.tag = tag;
  [...(m.options || []), { key: "data_dir" }, { key: "ports" }, { key: "ram" }, { key: "extra_env" }].forEach((o) => {
    const f = form.elements["opt:" + o.key];
    if (!f) return;
    if (f.type === "checkbox") { req.options[o.key] = f.checked ? "true" : "false"; return; }
    const v = f.value.trim();
    if (o.secret) { if (v) req.secrets[o.key] = v; } else if (v !== "") req.options[o.key] = v;
  });
  // The "Game port" box fills the ports option, unless the ports were typed under More settings.
  if (!req.options.ports) {
    const chosen = parseInt(form.elements.game_port.value, 10);
    const spec = publishedPorts(m, chosen);
    if (spec) req.options.ports = spec;
  }
  return req;
}

form.addEventListener("input", (e) => {
  if (e.target === form.elements.version) syncVersion();
  if (e.target === form.elements.id) idTouched = true;
  if (e.target === form.elements.game_port && form.elements["opt:ports"]) form.elements["opt:ports"].value = ""; // the simple box takes over
  if (e.target === form.elements.display_name && !idTouched && !editing) form.elements.id.value = slug(e.target.value);
  schedulePreview();
});

// ---------- live summary ----------
function schedulePreview() {
  clearTimeout(previewTimer);
  fitOK = false;
  $("enable").disabled = true;
  previewTimer = setTimeout(runPreview, 350);
}

function sumRow(dl, label, values) {
  if (!values || !values.length) return;
  dl.append(el("dt", "", label));
  const dd = el("dd");
  values.forEach((v) => dd.append(el("div", "", v)));
  dl.append(dd);
}

async function runPreview() {
  const m = moduleById(selected);
  const dl = $("sum-list");
  $("sum-title").textContent = m ? (form.elements.display_name.value.trim() || m.name) : "Pick a game";
  if (!m) return;
  showError("");
  const seq = ++previewSeq;
  const req = collect();
  if (editing) req.editing = true; // an existing id is not "already enabled" when it is being edited
  const res = await callAPI("/api/managed/preview", { method: "POST", body: JSON.stringify(req) });
  if (seq !== previewSeq) return; // a newer keystroke superseded this one
  dl.replaceChildren();
  $("tech").hidden = true;
  if (!res.ok) {
    const msg = await errorText(res);
    $("sum-status").className = "sum-status wait";
    $("sum-status").textContent = "Almost there: " + msg;
    sumRow(dl, "Image", m.needs_image ? [] : [m.image]);
    sumRow(dl, "Ports", m.ports);
    renderSetup([]);
    return;
  }
  const p = await res.json();
  fitOK = !!p.fits;
  $("sum-status").className = "sum-status " + (p.fits ? "ok" : "no");
  $("sum-status").textContent = p.fits ? "✓ Allowed by the operator's policy" : "✗ Outside the policy: " + (p.reason || "not allowed");
  sumRow(dl, "Container", [p.container]);
  sumRow(dl, "Image", [p.image, p.pinning ? "pinned by digest when installed" : ""].filter(Boolean));
  sumRow(dl, "Players connect to", p.connect ? [p.connect] : []);
  sumRow(dl, "Ports", p.ports);
  sumRow(dl, "Data folder", p.folders);
  sumRow(dl, "Memory limit", p.memory ? [p.memory] : []);
  renderSetup(p.setup || []);
  $("tech-service").textContent = p.service || "";
  $("tech-scope").textContent = p.scope || "";
  $("tech").hidden = false;
  $("enable").disabled = !fitOK;
}

// Host-side steps the dashboard cannot do for the operator (policy exception, network, firewall).
function renderSetup(steps) {
  $("host-setup").hidden = steps.length === 0;
  const ol = $("host-setup-list");
  ol.replaceChildren();
  steps.forEach((st) => {
    const li = el("li", st.done ? "setup-step done" : "setup-step");
    li.append(el("strong", "", (st.done ? "✓ " : "") + st.title));
    if (st.detail) li.append(el("p", "settings-help", st.detail));
    if (st.grants && st.grants.length && st.apply) {
      const review = el("button", "btn btn-primary", "Review what this allows…");
      review.type = "button";
      review.addEventListener("click", () => openException(st));
      li.append(review);
      const by = el("details", "tech");
      by.append(el("summary", "", "Or add the block to policy.yaml by hand"), el("pre", "", st.command || ""));
      li.append(by);
    } else if (st.command) {
      const pre = el("pre", "", st.command);
      const copy = el("button", "btn btn-ghost", "Copy");
      copy.type = "button";
      copy.addEventListener("click", async () => {
        try { await navigator.clipboard.writeText(st.command); copy.textContent = "Copied"; } catch { copy.textContent = "Select and copy"; }
        setTimeout(() => { copy.textContent = "Copy"; }, 2000);
      });
      li.append(pre, copy);
    }
    ol.append(li);
  });
}

// The security pop-up for a game that needs an exception. Accepting only reveals the command: the dashboard never
// writes policy.yaml, so the admin runs it on the host.
function openException(st) {
  const dlg = $("exception-dialog");
  const ul = $("exception-grants");
  ul.replaceChildren(...st.grants.map((g) => el("li", "", g)));
  $("exception-accept").checked = false;
  $("exception-apply").hidden = true;
  $("exception-command").textContent = st.apply;
  $("exception-copy").textContent = "Copy";
  dlg.showModal();
}
$("exception-accept").addEventListener("change", (e) => { $("exception-apply").hidden = !e.target.checked; });
$("exception-copy").addEventListener("click", async () => {
  const b = $("exception-copy");
  try { await navigator.clipboard.writeText($("exception-command").textContent); b.textContent = "Copied"; } catch { b.textContent = "Select and copy"; }
});
$("exception-recheck").addEventListener("click", () => { $("exception-dialog").close(); schedulePreview(); });
$("exception-cancel").addEventListener("click", () => $("exception-dialog").close());

// ---------- enable / edit ----------
form.addEventListener("submit", async (e) => {
  e.preventDefault();
  if (!fitOK) return;
  showError("");
  const req = collect();
  $("enable").disabled = true;
  let res;
  try {
    res = editing
      ? await callAPI(`/api/managed/games/${encodeURIComponent(editing)}`, { method: "PUT", body: JSON.stringify(req) })
      : await callAPI("/api/managed/games", { method: "POST", body: JSON.stringify(req) });
  } catch (err) {
    // Network drop: without this the Save button stays disabled until the page is reloaded.
    showError("Could not reach the server. Check the connection and try again.");
    $("enable").disabled = false;
    return;
  }
  if (!res.ok) { showError(await errorText(res)); $("enable").disabled = false; return; }
  const wasEditing = !!editing;
  if (copying) leaveCopy();
  if (!wasEditing) {
    generated = madeUpLine((await res.json().catch(() => ({}))).generated);
  }
  installId = req.id;
  seenInstalling[req.id] = true;
  showProgress(wasEditing ? "Applying your changes…" : `Setting up ${req.display_name || req.id}…`);
  if (wasEditing) leaveEdit();
  await loadGames();
});

let generated = "";
function showProgress(title) {
  $("progress-generated").textContent = generated;
  $("progress-generated").hidden = !generated;
  generated = "";
  form.hidden = true;
  $("progress").hidden = false;
  $("progress-title").textContent = title;
  $("progress-error").hidden = true;
  $("progress-done").hidden = true;
  $("progress-again").hidden = true;
  $("progress-bar").className = "progress-bar progress-indeterminate";
  document.querySelectorAll("#progress-steps li").forEach((li) => {
    li.className = li.dataset.step === "record" ? "done" : li.dataset.step === "install" ? "active" : "";
  });
  $("progress").scrollIntoView({ behavior: "smooth", block: "nearest" });
}

function updateProgress() {
  const g = games.find((x) => x.id === installId);
  if (!g || g.state === "installing") return;
  const steps = document.querySelectorAll("#progress-steps li");
  if (g.state === "ready") {
    steps.forEach((li) => { li.className = "done"; });
    $("progress-title").textContent = `${g.display_name || g.id} is ready`;
    $("progress-bar").className = "progress-bar progress-full";
    $("progress-done").hidden = false;
  } else {
    steps.forEach((li) => { if (li.dataset.step !== "record") li.className = li.dataset.step === "install" ? "failed" : ""; });
    $("progress-title").textContent = `${g.display_name || g.id} could not be set up`;
    $("progress-bar").className = "progress-bar progress-failed";
    $("progress-error").textContent = g.error || "The install failed. See the panel logs.";
    $("progress-error").hidden = false;
    $("progress-again").hidden = false;
    failedGame = g.id;
  }
  installId = null;
}

let failedGame = null; // the game whose last install or edit failed, so "Try again" can reopen its settings
$("progress-again").addEventListener("click", () => {
  $("progress").hidden = true;
  const g = failedGame && games.find((x) => x.id === failedGame);
  failedGame = null;
  if (g) { startEdit(g); return; }
  form.hidden = !selected;
  schedulePreview();
});

function startEdit(g) {
  editing = g.id;
  copying = null; // a copy left open must not turn this save into a copy_from request
  selected = g.module;
  idTouched = true;
  renderCatalogue();
  document.querySelectorAll(".pick").forEach((b) => { b.disabled = true; });
  form.reset();
  buildForm(g.options || {});
  form.elements.display_name.value = g.display_name || "";
  form.elements.id.value = g.id;
  form.elements.id.readOnly = true;
  form.elements.connect_address.value = g.connect_address || "";
  // A ports option that is just a different first port shows in the simple "Game port" box, not twice.
  const gp = chosenPort(moduleById(g.module), (g.options || {}).ports);
  if (gp) {
    form.elements.game_port.value = gp;
    const adv = form.elements["opt:ports"];
    if (adv) adv.value = "";
  }
  if (g.options && g.options.image) form.elements.image.value = g.options.image;
  $("basics-title").textContent = `Settings for ${g.display_name || g.id}`;
  $("enable").textContent = "Save and recreate";
  $("cancel-edit").hidden = false;
  form.hidden = false;
  showTab("add");
  $("progress").hidden = true;
  schedulePreview();
  form.scrollIntoView({ behavior: "smooth", block: "nearest" });
}

// startCopy opens the add form filled from g's settings, for a new game of the same module (a second world, a
// friends' server). Its folder, ports and wiring are left empty so they follow the new id; secrets are left empty
// and the server carries them across (copy_from), so nothing secret ever reaches the browser.
function startCopy(g) {
  const m = moduleById(g.module);
  if (!m) { toast("That game's module is not installed.", "error"); return; }
  editing = null;
  copying = g.id;
  selected = g.module;
  idTouched = false;
  renderCatalogue();
  document.querySelectorAll(".pick").forEach((b) => { b.disabled = true; });
  form.reset();
  const auto = new Set((m.options || []).filter((o) => o.auto).map((o) => o.key));
  const vals = {};
  Object.entries(g.options || {}).forEach(([k, v]) => { if (!auto.has(k) && k !== "data_dir" && k !== "ports") vals[k] = v; });
  buildForm(vals);
  form.elements.display_name.value = `${g.display_name || g.id} copy`;
  form.elements.id.value = slug(form.elements.display_name.value);
  form.elements.id.readOnly = false;
  if (g.options && g.options.image) form.elements.image.value = g.options.image;
  $("basics-title").textContent = `A copy of ${g.display_name || g.id}`;
  $("enable").textContent = "Enable the copy";
  $("cancel-edit").hidden = false;
  form.hidden = false;
  showTab("add");
  $("progress").hidden = true;
  schedulePreview();
  form.scrollIntoView({ behavior: "smooth", block: "nearest" });
  form.elements.display_name.select();
}

function leaveCopy() {
  copying = null;
  selected = null;
  $("basics-title").textContent = "Name it";
  $("enable").textContent = "Enable";
  $("cancel-edit").hidden = true;
  document.querySelectorAll(".pick").forEach((b) => { b.disabled = false; });
  renderCatalogue();
}

// leaveEdit puts the form back to "add a game": after Cancel, and after a saved edit. Without it `editing` stays
// set, the catalogue stays disabled and every later Add or Enable silently does nothing (or sends a PUT).
function leaveEdit() {
  editing = null;
  selected = null;
  form.elements.id.readOnly = false;
  $("basics-title").textContent = "Name it";
  $("enable").textContent = "Enable";
  $("cancel-edit").hidden = true;
  document.querySelectorAll(".pick").forEach((b) => { b.disabled = false; });
  renderCatalogue();
}

$("cancel-edit").addEventListener("click", () => {
  const wasCopy = copying;
  form.hidden = true;
  if (wasCopy) leaveCopy(); else leaveEdit();
  showTab("fleet"); // Cancel goes back to where the edit or copy started
});

// ---------- modules from a source ----------
const srcErr = (msg) => { $("source-error").textContent = msg; $("source-error").hidden = !msg; };
let previewed = null; // {url, sha256}

async function loadSources() {
  const res = await callAPI("/api/managed/modules/sources");
  if (!res.ok) return;
  const v = await res.json();
  $("sources").hidden = !v.enabled;
  $("tab-modules").hidden = !v.enabled;
  if (!v.enabled) return;
  const keys = $("sources-keys");
  keys.replaceChildren();
  (v.keys || []).forEach((k) => {
    const li = el("li", "session-row");
    const info = el("div");
    info.append(el("b", "", k.name), document.createElement("br"),
      el("small", "", `fingerprint ${k.fingerprint} · ${k.modules && k.modules.length ? "signed " + k.modules.join(", ") : "no installed module is signed by it"}`));
    li.append(info);
    keys.append(li);
  });
  $("mod-catalogue").hidden = !v.catalogue;
  if (v.catalogue) loadCatalogue();
  const list = $("source-installed");
  list.replaceChildren();
  v.installed.forEach((m) => {
    const li = el("li", "session-row");
    const info = el("div");
    info.append(el("b", "", `${m.name || m.id} (${m.id})`), document.createElement("br"),
      el("small", "", `${m.signed_by ? "signed by " + m.signed_by + (m.signer_retired ? " (key no longer trusted: update to re-sign it under a trusted key)" : "") : "pinned by hash"} · sha256 ${m.sha256.slice(0, 12)} · ${m.source}`));
    li.append(info);
    const rm = el("button", "btn btn-ghost btn-danger", "Remove");
    rm.type = "button";
    rm.disabled = m.in_use;
    rm.title = m.in_use ? "A game still uses this module: disable it first" : "";
    rm.addEventListener("click", async () => {
      const password = $("source-pw").value;
      if (!password) { srcErr("Type your password in the box above the list to remove a module."); $("source-pw").focus(); return; }
      srcErr("");
      const r = await callAPI(`/api/managed/modules/remote/${encodeURIComponent(m.id)}/remove`, { method: "POST", body: JSON.stringify({ password }) });
      if (!r.ok) { toast(await errorText(r, "Remove"), "error"); return; }
      $("source-pw").value = "";
      toast(`${m.id} removed.`, "ok");
      await reloadModules();
      loadSources();
    });
    const up = el("button", "btn btn-ghost", "Check for update");
    up.type = "button";
    up.addEventListener("click", () => checkUpdate(m));
    li.append(up, rm);
    list.append(li);
  });
}

let updating = null; // {id, sha256}
const base = (id) => `/api/managed/modules/remote/${encodeURIComponent(id)}/update`;

async function checkUpdate(m) {
  srcErr("");
  $("update-preview").hidden = true;
  updating = null;
  const res = await callAPI(base(m.id) + "/preview", { method: "POST", body: "{}" });
  if (!res.ok) { srcErr(await errorText(res)); return; }
  const v = await res.json();
  if (v.up_to_date) { toast(`${m.id} is up to date.`, "ok"); return; }
  updating = { id: m.id, sha256: v.sha256 };
  $("update-title").textContent = `${v.name || m.id} (${m.id})`;
  $("update-signer").textContent = v.rekeyed ? `${v.signed_by} (takes over from ${v.was_signed_by}, a key you no longer trust)` : v.signed_by;
  $("update-sha").textContent = v.sha256.slice(0, 16) + "…";
  for (const [id, lines] of [["update-added", v.added], ["update-removed", v.removed]]) {
    const ul = $(id);
    ul.replaceChildren();
    (lines && lines.length ? lines : ["nothing"]).forEach((l) => ul.append(el("li", "", l)));
  }
  $("update-preview").hidden = false;
}

$("update-cancel").addEventListener("click", () => { updating = null; $("update-preview").hidden = true; });

$("update-apply").addEventListener("click", async () => {
  if (!updating) return;
  const password = $("source-pw").value;
  if (!password) { srcErr("Type your password in the box below to update."); $("source-pw").focus(); return; }
  srcErr("");
  const res = await callAPI(base(updating.id), { method: "POST", body: JSON.stringify({ sha256: updating.sha256, password }) });
  $("source-pw").value = "";
  if (!res.ok) { srcErr(await errorText(res)); return; }
  const v = await res.json();
  updating = null;
  $("update-preview").hidden = true;
  toast(v.note || `${v.id} updated.`, "ok");
  await reloadModules();
  loadSources();
});

async function loadCatalogue() {
  const list = $("catalogue-list");
  const res = await callAPI("/api/managed/modules/catalogue");
  list.replaceChildren();
  if (!res.ok) { list.append(el("li", "hero-sub", await errorText(res, "Catalogue"))); return; }
  const v = await res.json();
  if (!v.modules.length) list.append(el("li", "hero-sub", "The catalogue is empty."));
  const label = { available: "", installed: "installed", update: "newer release listed", loaded: "already loaded (not from a source)" };
  v.modules.forEach((m) => {
    const li = el("li", "session-row");
    const info = el("div");
    info.append(el("b", "", `${m.name || m.id} (${m.id})`), document.createElement("br"),
      el("small", "", [m.description, m.version ? "release " + m.version : "", label[m.state]].filter(Boolean).join(" · ")));
    li.append(info);
    if (m.state === "available") {
      const b = el("button", "btn btn-ghost", "Look at it");
      b.type = "button";
      b.addEventListener("click", () => { $("source-form").elements.url.value = m.url; $("source-form").requestSubmit(); $("source-form").scrollIntoView({ behavior: "smooth" }); });
      li.append(b);
    }
    list.append(li);
  });
}

$("source-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  srcErr("");
  $("source-preview").hidden = true;
  const url = e.target.elements.url.value.trim();
  const res = await callAPI("/api/managed/modules/remote/preview", { method: "POST", body: JSON.stringify({ url }) });
  if (!res.ok) { srcErr(await errorText(res)); return; }
  const v = await res.json();
  previewed = { url, sha256: v.sha256 };
  $("source-title").textContent = `${v.name} (${v.id})`;
  $("source-desc").textContent = v.description || "";
  $("source-signer").textContent = v.signed_by;
  $("source-sha").textContent = v.sha256.slice(0, 16) + "…";
  const ul = $("source-review");
  ul.replaceChildren();
  (v.review || []).forEach((l) => ul.append(el("li", "", l)));
  $("source-preview").hidden = false;
  $("source-install").elements.password.focus();
});

$("source-cancel").addEventListener("click", () => { previewed = null; $("source-preview").hidden = true; });

$("source-install").addEventListener("submit", async (e) => {
  e.preventDefault();
  if (!previewed) return;
  srcErr("");
  const res = await callAPI("/api/managed/modules/remote/install", { method: "POST", body: JSON.stringify({ ...previewed, password: e.target.elements.password.value }) });
  e.target.reset();
  if (!res.ok) { srcErr(await errorText(res)); return; }
  const v = await res.json();
  previewed = null;
  $("source-preview").hidden = true;
  $("source-form").reset();
  toast(`${v.id} installed, signed by ${v.signed_by}. It is in the list below.`, "ok");
  await reloadModules();
  loadSources();
});

// ---------- start ----------
(async () => {
  const mres = await callAPI("/api/managed/modules");
  if (mres.status === 404) {
    $("games-off").hidden = false;
    $("setup-section").hidden = true;
    $("tab-add").hidden = true;
    return;
  }
  if (mres.ok) modules = await mres.json();
  else { toast(await errorText(mres, "Loading the games"), "error"); return; }
  renderCatalogue();
  await loadGames();
  selectFromHash();
  loadSources();
})();

// /games#module-<id> (linked from Settings → Game modules) picks that game.
function selectFromHash() {
  const m = /^#module-(.+)$/.exec(location.hash);
  if (!m || editing || !moduleById(decodeURIComponent(m[1]))) return;
  const id = decodeURIComponent(m[1]);
  showTab("add");
  choose(id);
  const card = document.getElementById(`module-${id}`);
  if (card) card.scrollIntoView({ behavior: "smooth", block: "start" });
}
window.addEventListener("hashchange", selectFromHash);

// buildWipeForm fills the inline "Disable and delete" form of one game: two
// separate ticks (data folders, backups), the game's id typed out, and the
// admin's password. Nothing is deleted without all of them.
function buildWipeForm(form, g, toggle) {
  const name = g.display_name || g.id;
  const tick = (label) => {
    const l = el("label", "wipe-tick");
    const cb = document.createElement("input");
    cb.type = "checkbox";
    l.append(cb, document.createTextNode(" " + label));
    return [l, cb];
  };
  const [dataL, dataCB] = tick("Delete its data folders (the world, configs and everything else the game saved)");
  const [bakL, bakCB] = tick("Delete its backups too (without them a deleted world cannot be restored)");
  const id = document.createElement("input");
  id.type = "text"; id.placeholder = `Type ${g.id} to confirm`; id.autocomplete = "off";
  const pw = document.createElement("input");
  pw.type = "password"; pw.placeholder = "Your password"; pw.autocomplete = "current-password";
  const go = el("button", "btn btn-danger", "Disable and delete");
  go.type = "button";
  const no = el("button", "btn btn-ghost", "Cancel");
  no.type = "button";
  const err = el("p", "settings-error");
  err.hidden = true;
  no.addEventListener("click", () => { form.hidden = true; });
  go.addEventListener("click", async () => {
    err.hidden = true;
    if (!dataCB.checked && !bakCB.checked) { err.textContent = "Tick what to delete, or use plain Disable."; err.hidden = false; return; }
    go.disabled = true;
    const res = await callAPI(`/api/managed/games/${encodeURIComponent(g.id)}`, {
      method: "DELETE",
      body: JSON.stringify({ delete_data: dataCB.checked, delete_backups: bakCB.checked, confirm_id: id.value.trim(), password: pw.value }),
    });
    go.disabled = false;
    pw.value = "";
    if (!res.ok) { err.textContent = await errorText(res, "Disable"); err.hidden = false; return; }
    toast(`${name} disabled and its data deleted.`, "ok");
    await loadGames();
  });
  form.append(
    el("p", "allow-note", "The game must be stopped. This cannot be undone."),
    dataL, bakL, id, pw, go, no, err);
  toggle.setAttribute("aria-expanded", "false");
}

// A ⋯ menu closes when the click lands anywhere else.
document.addEventListener("click", (e) => {
  document.querySelectorAll(".card-menu[open]").forEach((d) => { if (!d.contains(e.target)) d.open = false; });
});
