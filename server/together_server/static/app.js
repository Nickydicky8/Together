"use strict";
const $ = (id) => document.getElementById(id);
const state = { devices: [], catalog: [], drafts: {}, logs: {}, user: null };
let pollTimer = null;

// ---------------------------------------------------------------------------
// Demo mode. Everything below `demoApi` runs in the browser only: while demo.on is true,
// api() never calls fetch(), so nothing can reach the server or any computer.
// ---------------------------------------------------------------------------
const demo = { on: false, db: null, viewOpen: {} };
const DEMO_BROWSERS = [["chrome", "Google Chrome"], ["edge", "Microsoft Edge"], ["firefox", "Mozilla Firefox"], ["brave", "Brave"],
  ["opera", "Opera"], ["vivaldi", "Vivaldi"], ["chromium", "Chromium"], ["librewolf", "LibreWolf"], ["waterfox", "Waterfox"],
  ["floorp", "Floorp"], ["duckduckgo", "DuckDuckGo"]].map(([key, label]) => ({ key, label }));

const isoNow = (offsetMs = 0) => new Date(Date.now() + offsetMs).toISOString().replace(/\.\d+Z$/, "Z");

function demoInit() {
  const base = {
    kind: "windows", screenshots: null, live_frames: false,
    managed_users: ["alex"], agent_version: "demo", grace_seconds: 10, applied: true, lock_now_pending: false,
    recovery_active: false, locked: false, lock_until: null, admin_until: null, admin_active: false, policy_version: 4,
    live_view_until: null, live_view_url: null, live_view_state: "",
    enrolled_at: isoNow(-86400000 * 9),
  };
  demo.db = {
    nextId: 3, nextAudit: 100,
    devices: [
      { ...base, id: 1, name: "Gaming PC", hostname: "DESKTOP-DEMO", online: true, last_seen: isoNow(-3000),
        browsers: { mode: "allow_only", allowed: ["chrome"] } },
      { ...base, id: 2, name: "Laptop", hostname: "LAPTOP-DEMO", online: false, last_seen: isoNow(-3 * 3600000),
        browsers: { mode: "off", allowed: [] } },
      { ...base, id: 3, name: "My Android phone", hostname: "Pixel (demo)", kind: "android", online: true, last_seen: isoNow(-4000),
        managed_users: ["owner"], browsers: { mode: "off", allowed: [] },
        screenshots: { interval_minutes: 5, count: 0, last: null, retention_days: 7 } },
    ],
    shots: demoShots(),
    audit: [
      { id: 1, ts: isoNow(-86400000 * 9), actor: "system", device_id: 1, action: "device_enrolled", detail: "Gaming PC (DESKTOP-DEMO), managed=alex" },
      { id: 2, ts: isoNow(-86400000 * 9 + 60000), actor: "demo", device_id: 1, action: "browsers_changed", detail: "only: chrome" },
      { id: 3, ts: isoNow(-3600000 * 5), actor: "device:Gaming PC", device_id: 1, action: "browser_blocked", detail: "firefox.exe x2" },
    ],
  };
}

function demoPic(label, t, hue) {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="270" height="585" viewBox="0 0 270 585">` +
    `<rect width="270" height="585" fill="hsl(${hue},45%,92%)"/><rect width="270" height="44" fill="hsl(${hue},45%,35%)"/>` +
    `<text x="16" y="28" font-family="sans-serif" font-size="15" fill="#fff">${label}</text>` +
    `<rect x="16" y="70" width="238" height="90" rx="10" fill="#fff"/><rect x="16" y="176" width="238" height="140" rx="10" fill="#fff"/>` +
    `<rect x="16" y="332" width="238" height="90" rx="10" fill="#fff"/>` +
    `<text x="135" y="560" text-anchor="middle" font-family="sans-serif" font-size="12" fill="#666">demo picture · ${t}</text></svg>`;
  return "data:image/svg+xml;charset=utf-8," + encodeURIComponent(svg);
}
function demoShots() {
  const apps = ["Chrome", "Messages", "YouTube", "Settings", "Maps", "Photos"];
  return Array.from({ length: 14 }, (_, i) => {
    const ts = isoNow(-(i * 7 + 2) * 60000 * 5);
    return { id: 14 - i, taken_at: ts, size: 120000, app_label: apps[i % apps.length],
      url: demoPic(apps[i % apps.length], fmtTime(ts), (i * 47) % 360) };
  });
}

function demoLog(did, action, detail) {
  demo.db.audit.unshift({ id: demo.db.nextAudit++, ts: isoNow(), actor: "demo", device_id: did, action, detail: detail || "" });
}
function demoSettle(d) {
  // Pretend the PC confirms after a moment, like the real thing does.
  d.applied = false;
  if (d.online) setTimeout(() => { d.applied = true; d.lock_now_pending = false; d.last_seen = isoNow();
    if (d.admin_until) d.admin_active = true;
    if (d.live_view_until) d.live_view_state = "on"; refresh().catch(() => {}); }, 1800);
}
function demoTick() {  // expire timed states like the server would
  for (const d of demo.db.devices) {
    if (d.lock_until && new Date(d.lock_until) < new Date()) { d.locked = false; d.lock_until = null; }
    if (d.admin_until && new Date(d.admin_until) < new Date()) { d.admin_until = null; d.admin_active = false; }
    if (d.live_view_until && new Date(d.live_view_until) < new Date()) { d.live_view_until = null; d.live_view_url = null; d.live_view_state = ""; }
    if (d.online) d.last_seen = isoNow(-2000);
    if (d.kind === "android") { d.screenshots.count = demo.db.shots.length; d.screenshots.last = demo.db.shots[0] ? demo.db.shots[0].taken_at : null; }
    d.live_frames = !!(d.kind === "android" && d.live_view_until);
  }
}

async function demoApi(path, method, body) {
  await new Promise((r) => setTimeout(r, 120));
  demoTick();
  const db = demo.db;
  let m;
  if (path === "/api/auth/me") return { username: "Demo" };
  if (path === "/api/browsers") return { browsers: DEMO_BROWSERS };
  if (path === "/api/auth/password") return { ok: true };  // pretend; nothing is stored
  if (path === "/api/devices") return { devices: JSON.parse(JSON.stringify(db.devices)), server_time: isoNow() };
  if ((m = path.match(/^\/api\/audit\?device_id=(\d+)/))) return { entries: db.audit.filter((a) => a.device_id === +m[1]).slice(0, 8) };
  if (path === "/api/enrollment-codes") return { code: "DEMO-1234", expires_at: isoNow(900000) };
  if ((m = path.match(/^\/api\/devices\/(\d+)\/screenshots(?:\?.*)?$/))) {
    const d = db.devices.find((x) => x.id === +m[1]);
    if (method === "PUT") { d.screenshots.interval_minutes = body.interval_minutes; demoLog(d.id, "screenshots_set", body.interval_minutes ? `every ${body.interval_minutes} min` : "off"); demoSettle(d); return JSON.parse(JSON.stringify(d)); }
    if (method === "DELETE") { const n = db.shots.length; db.shots = []; demoLog(d.id, "screenshots_deleted", `${n} deleted`); return { deleted: n }; }
    return { screenshots: db.shots };
  }
  if ((m = path.match(/^\/api\/devices\/(\d+)(?:\/(.+))?$/))) {
    const d = db.devices.find((x) => x.id === +m[1]);
    if (!d) throw new Error("no such device");
    const act = m[2];
    if (method === "DELETE") { db.devices = db.devices.filter((x) => x !== d); return { ok: true }; }
    d.policy_version++;
    if (act === "lock" && body.mode === "once") { d.lock_now_pending = true; demoLog(d.id, "lock_now", "one-time lock"); }
    else if (act === "lock") {
      d.locked = true; d.lock_until = body.minutes ? isoNow(body.minutes * 60000) : null;
      demoLog(d.id, "hold_lock", d.lock_until ? "until " + d.lock_until : "until unlocked");
    } else if (act === "unlock") { d.locked = false; d.lock_until = null; demoLog(d.id, "unlock"); }
    else if (act === "browsers") {
      d.browsers = { mode: body.mode, allowed: body.mode === "off" ? [] : [...body.allowed] };
      demoLog(d.id, "browsers_changed", body.mode === "off" ? "off" : "only: " + body.allowed.join(", "));
    } else if (act === "admin-window") {
      d.admin_open_ended = body.minutes == null;
      d.admin_until = isoNow(d.admin_open_ended ? 3650 * 86400000 : body.minutes * 60000); d.admin_active = false;
      demoLog(d.id, "admin_window_opened", d.admin_open_ended ? "until unlocked" : body.minutes + " min");
    } else if (act === "live-view") {
      d.live_view_until = isoNow(body.minutes * 60000); d.live_view_url = d.kind === "android" ? null : "demo:"; d.live_view_state = "";
      demoLog(d.id, "live_view_started", body.minutes + " min");
    } else if (act === "live-view/end") {
      d.live_view_until = null; d.live_view_url = null; d.live_view_state = ""; demoLog(d.id, "live_view_stopped", "stopped by controller");
    } else if (act === "admin-window/end") { d.admin_until = null; d.admin_open_ended = false; d.admin_active = false; demoLog(d.id, "admin_window_closed", "ended early"); }
    demoSettle(d);
    return JSON.parse(JSON.stringify(d));
  }
  throw new Error("Not available in the demo");
}

// ---------------------------------------------------------------------------
function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (k === "class") el.className = v;
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (v === true) el.setAttribute(k, "");
    else if (v !== false && v != null) el.setAttribute(k, v);
  }
  for (const kid of kids.flat()) el.append(kid instanceof Node ? kid : document.createTextNode(kid ?? ""));
  return el;
}

async function api(path, method = "GET", body) {
  if (demo.on) return demoApi(path, method, body);
  const res = await fetch(path, {
    method,
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-Together": "1" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  let data = {};
  try { data = await res.json(); } catch (_) {}
  if (res.status === 401 && path !== "/api/auth/login") { showLogin(); throw new Error("Signed out"); }
  if (!res.ok) throw new Error(data.error || `Request failed (${res.status})`);
  return data;
}

let toastTimer;
function toast(msg, bad = false) {
  const t = $("toast");
  t.textContent = msg; t.className = "toast" + (bad ? " bad" : ""); t.hidden = false;
  clearTimeout(toastTimer); toastTimer = setTimeout(() => (t.hidden = true), bad ? 6000 : 3500);
}

function fmtTime(iso) {
  if (!iso) return "never";
  return new Date(iso).toLocaleString([], { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" });
}
function ago(iso) {
  if (!iso) return "never";
  const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (s < 90) return "just now";
  if (s < 3600) return Math.round(s / 60) + " min ago";
  if (s < 86400) return Math.round(s / 3600) + " h ago";
  return Math.round(s / 86400) + " d ago";
}

// ----- views -----
function showLogin() {
  clearInterval(pollTimer);
  $("dashView").hidden = true; $("who").hidden = true; $("loginView").hidden = false;
  api("/api/auth/info").then((r) => { $("userLabel").hidden = !r.needs_username; }).catch(() => {});
}
function showDash() {
  $("loginView").hidden = true; $("dashView").hidden = false; $("who").hidden = false;
  $("whoName").textContent = state.user;
  $("demoBanner").hidden = !demo.on;
  $("codeBtn").textContent = demo.on ? "Generate a sample code" : "Generate enrollment code";
}

$("loginForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = new FormData(e.target);
  $("loginErr").textContent = "";
  try {
    const r = await api("/api/auth/login", "POST", { username: f.get("username") || "", password: f.get("password") });
    state.user = r.username; e.target.reset(); await start();
  } catch (err) { $("loginErr").textContent = err.message; }
});
$("logoutBtn").addEventListener("click", async () => {
  if (demo.on) return location.reload();
  await api("/api/auth/logout", "POST", {}).catch(() => {}); showLogin();
});
$("pwBtn").addEventListener("click", () => { $("pwCard").hidden = false; $("pwErr").textContent = ""; $("pwCard").scrollIntoView({ behavior: "smooth" }); });
$("pwCancel").addEventListener("click", () => { $("pwForm").reset(); $("pwCard").hidden = true; });
$("pwForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = new FormData(e.target);
  $("pwErr").textContent = "";
  if (f.get("new") !== f.get("new2")) { $("pwErr").textContent = "The two new passwords don't match."; return; }
  try {
    await api("/api/auth/password", "POST", { old: f.get("old"), new: f.get("new") });
    e.target.reset(); $("pwCard").hidden = true;
    toast(demo.on ? "Demo: password not really changed" : "Password changed");
  } catch (err) { $("pwErr").textContent = err.message; }
});
$("demoBtn").addEventListener("click", async () => { demo.on = true; demoInit(); state.user = "Demo"; await start(); });
$("exitDemo").addEventListener("click", () => location.reload());

$("codeBtn").addEventListener("click", async () => {
  try {
    const r = await api("/api/enrollment-codes", "POST", {});
    $("codeVal").textContent = r.code;
    $("codeCmd").textContent = demo.on
      ? "(demo) In the real app this shows the command to run on the PC, with a one-time code."
      : `Windows: together-agent.exe enroll --server ${location.origin} --code ${r.code} --managed-user <WindowsUsername>\nAndroid: open the Together app and enter ${location.origin} and the code ${r.code}`;
    $("codeOut").hidden = false;
  } catch (err) { toast(err.message, true); }
});

// ----- device actions -----
async function act(label, fn) {
  try { await fn(); toast(`${label} — sent. Waiting for the device to confirm…`); await refresh(); }
  catch (err) { toast(`${label} failed: ${err.message}`, true); }
}
const lockOnce = (d) => act("Lock now", () => api(`/api/devices/${d.id}/lock`, "POST", { mode: "once" }));
const hold = (d, minutes) => act("Keep locked", () => api(`/api/devices/${d.id}/lock`, "POST", { mode: "hold", minutes }));
const unlock = (d) => act("Unlock", () => api(`/api/devices/${d.id}/unlock`, "POST", {}));
const openAdmin = (d, minutes) => act("Admin window", () => api(`/api/devices/${d.id}/admin-window`, "POST", { minutes }));
const openLive = (d, minutes) => act("Live view", () => api(`/api/devices/${d.id}/live-view`, "POST", { minutes }));
const endLive = (d) => act("Stop live view", () => api(`/api/devices/${d.id}/live-view/end`, "POST", {}));
const endAdmin = (d) => act("End admin window", () => api(`/api/devices/${d.id}/admin-window/end`, "POST", {}));
async function removeDevice(d) {
  if (!confirm(`Remove ${d.name}? Restrictions already on the PC keep running until the agent is uninstalled or recovered.`)) return;
  try { await api(`/api/devices/${d.id}`, "DELETE"); toast("Device removed"); await refresh(); }
  catch (err) { toast(err.message, true); }
}

function draftFor(d) {
  if (!state.drafts[d.id]) state.drafts[d.id] = { dirty: false, mode: d.browsers.mode, allowed: new Set(d.browsers.allowed) };
  const dr = state.drafts[d.id];
  if (!dr.dirty) { dr.mode = d.browsers.mode; dr.allowed = new Set(d.browsers.allowed); }
  return dr;
}
async function saveBrowsers(d) {
  const dr = state.drafts[d.id];
  if (dr.mode === "allow_only" && dr.allowed.size === 0) return toast("Pick at least one allowed browser", true);
  try {
    await api(`/api/devices/${d.id}/browsers`, "PUT", { mode: dr.mode, allowed: [...dr.allowed] });
    dr.dirty = false; toast("Browser rules saved — waiting for the device to confirm…"); await refresh();
  } catch (err) { toast(err.message, true); }
}

// ----- rendering -----
function statusPills(d) {
  const p = [];
  p.push(h("span", { class: "pill " + (d.online ? "ok" : "bad") }, d.online ? "Online" : "Offline"));
  if (d.locked) p.push(h("span", { class: "pill lock" }, "Locked"));
  if (d.admin_until) p.push(h("span", { class: "pill warn" }, "Admin window"));
  if (d.recovery_active) p.push(h("span", { class: "pill warn" }, "Recovery mode"));
  if (d.browsers.mode === "allow_only") p.push(h("span", { class: "pill ok" }, "Browsers restricted"));
  return h("div", { class: "pills" }, p);
}

function applyBanner(d) {
  if (!d.online && !d.applied) return h("div", { class: "apply wait" }, "Device is offline — changes will apply the next time it connects.");
  if (!d.applied || d.lock_now_pending) return h("div", { class: "apply wait" }, "Waiting for the device to confirm…");
  return h("div", { class: "apply ok" }, `✓ Applied on the device (last seen ${ago(d.last_seen)})`);
}

function lockSection(d) {
  const kids = [h("h3", {}, "Lock")];
  if (d.locked) {
    kids.push(h("p", {}, d.lock_until ? `Held locked until ${fmtTime(d.lock_until)}.` : "Held locked until you unlock it."));
    kids.push(h("button", { class: "primary", onclick: () => unlock(d) }, "Unlock"));
  } else {
    kids.push(h("button", { class: "bigbtn", onclick: () => lockOnce(d) }, "🔒 Lock now"));
    kids.push(h("p", { class: "muted sm" }, "Locks the screen once. The person can sign back in. To keep it locked, choose a duration:"));
    const seg = h("div", { class: "seg" });
    for (const [label, m] of [["30 min", 30], ["1 hour", 60], ["2 hours", 120], ["Until I unlock", null]])
      seg.append(h("button", { onclick: () => hold(d, m) }, label));
    kids.push(seg);
  }
  return h("div", {}, kids);
}

function adminSection(d) {
  const kids = [h("h3", {}, "Admin access")];
  if (d.admin_until) {
    const until = d.admin_open_ended ? "you turn it off" : fmtTime(d.admin_until);
    kids.push(h("p", {}, d.admin_active
      ? `Admin access is on until ${until}. They need to sign out and back in to use it.`
      : `Admin access will turn on shortly and last until ${until}.`));
    kids.push(h("button", { class: "secondary", onclick: () => endAdmin(d) }, "End now"));
  } else {
    kids.push(h("p", { class: "muted sm" },
      "Lets the person install or remove software as an administrator for a limited time. Normally they can't."));
    const seg = h("div", { class: "seg two" });
    for (const [label, m] of [["30 min", 30], ["1 hour", 60], ["2 hours", 120], ["Until I unlock", null]])
      seg.append(h("button", { onclick: () => openAdmin(d, m) }, label));
    kids.push(seg);
  }
  return h("div", {}, kids);
}

function liveStatusText(d) {
  const s = d.live_view_state || "";
  if (!d.online) return "That PC is offline, so nothing has started. It will start when the PC reconnects, if there is time left.";
  if (s === "on" || s.startsWith("on (")) {
    const note = s.startsWith("on (") ? ` Note: ${s.slice(4, -1)}.` : "";
    return `Live. A red LIVE VIEW badge is showing on their screen.${note}`;
  }
  if (s === "starting") return "Starting. OBS takes a few seconds to come up…";
  if (s.startsWith("failed:")) return `Couldn't start (${s.slice(7).trim()}). It will try again every minute.`;
  if (s === "not allowed on this PC") return "This PC hasn't allowed live view. On that PC an administrator has to run: together-agent.exe config --allow-live-view on";
  if (s === "waiting for someone to be signed in") return "Waiting: nobody is signed in on that PC's screen right now.";
  if (s === "stopped on this PC") return "They closed it on the PC. Start a new one if you still need it.";
  return d.applied ? "Starting…" : "Waiting for the PC to pick this up…";
}

function liveSection(d) {
  const kids = [h("h3", {}, "Live view")];
  if (d.live_view_until) {
    kids.push(h("p", {}, `Open until ${fmtTime(d.live_view_until)}. ${liveStatusText(d)}`));
    const row = h("div", { class: "row" });
    if (demo.on) {
      row.append(h("button", { class: "primary", onclick: () => { demo.viewOpen[d.id] = !demo.viewOpen[d.id]; render(); } },
        demo.viewOpen[d.id] ? "Hide the picture" : "Open view"));
    } else {
      row.append(h("a", { class: "button primary", href: d.live_view_url, target: "_blank", rel: "noopener noreferrer" }, "Open view"));
    }
    row.append(h("button", { class: "secondary", onclick: () => endLive(d) }, "Stop now"));
    kids.push(row);
    if (demo.on && demo.viewOpen[d.id])
      kids.push(h("div", { class: "mockview" }, h("div", {}, "Demo picture"), h("small", {}, "Your OBS scene (screens and webcam) would appear here, in a new tab, once the PC is live.")));
  } else {
    kids.push(h("p", { class: "muted sm" },
      "Watch what their OBS shows (your screens and webcam scene), for a limited time. A red LIVE VIEW badge shows on their screen the whole time, it stops by itself, and it is logged below."));
    const seg = h("div", { class: "seg two" });
    for (const [label, m] of [["15 min", 15], ["30 min", 30], ["1 hour", 60], ["2 hours", 120]])
      seg.append(h("button", { onclick: () => openLive(d, m) }, label));
    kids.push(seg);
  }
  return h("div", {}, kids);
}

// ----- Android: live frames and screenshots -----
const liveEls = {};   // one <img> per device, kept across re-renders so it doesn't flicker
function liveFrameEl(d) {
  let e = liveEls[d.id];
  if (!e) {
    e = liveEls[d.id] = { img: h("img", { class: "liveimg", alt: "Live view of the phone" }), msg: h("p", { class: "muted sm" }, "Waiting for the first picture…"), timer: null };
    e.box = h("div", { class: "livebox" }, e.img, e.msg);
    e.img.hidden = true;
  }
  if (!e.timer) {
    const tick = async () => {
      if (demo.on) {
        e.img.src = demoPic("Live (demo)", new Date().toLocaleTimeString(), 200); e.img.hidden = false; e.msg.hidden = true; return;
      }
      const probe = new Image();
      probe.onload = () => { e.img.src = probe.src; e.img.hidden = false; e.msg.hidden = true; };
      probe.onerror = () => { e.msg.hidden = false; e.msg.textContent = "Waiting for a picture from the phone…"; };
      probe.src = `/api/devices/${d.id}/live-frame?t=${Date.now()}`;
    };
    tick(); e.timer = setInterval(tick, 2000);
  }
  return e.box;
}
function stopLiveFrame(id) {
  const e = liveEls[id];
  if (e && e.timer) { clearInterval(e.timer); e.timer = null; e.img.hidden = true; e.msg.hidden = false; e.msg.textContent = "Waiting for the first picture…"; }
}

function phoneLiveSection(d) {
  const kids = [h("h3", {}, "Live view")];
  if (d.live_view_until) {
    const s = d.live_view_state || "";
    kids.push(h("p", {}, `On until ${fmtTime(d.live_view_until)}. ` + (!d.online ? "The phone is offline; it will start when it reconnects."
      : s.startsWith("failed") ? `Couldn't start (${s.slice(7).trim()}).` : "A notification on the phone says it is being viewed.")));
    kids.push(liveFrameEl(d));
    kids.push(h("button", { class: "secondary", onclick: () => endLive(d) }, "Stop now"));
  } else {
    stopLiveFrame(d.id);
    kids.push(h("p", { class: "muted sm" },
      "See the phone's screen as a picture that refreshes every couple of seconds, for a limited time. Nothing is recorded. The phone shows a notification the whole time, it stops by itself, and it is logged below."));
    const seg = h("div", { class: "seg two" });
    for (const [label, m] of [["5 min", 5], ["15 min", 15], ["30 min", 30], ["1 hour", 60]])
      seg.append(h("button", { onclick: () => openLive(d, m) }, label));
    kids.push(seg);
  }
  return h("div", {}, kids);
}

const shotCache = {};   // device id -> { key, el, shown }
async function loadShots(d, more) {
  const c = shotCache[d.id] || (shotCache[d.id] = { key: "", el: h("div", { class: "shots" }), shown: 24, list: [] });
  const key = `${d.screenshots.count}|${d.screenshots.last}`;
  if (!more && c.key === key) return;
  c.key = key;
  try { c.list = (await api(`/api/devices/${d.id}/screenshots?limit=200`)).screenshots; } catch (_) { return; }
  c.shown = more ? c.shown + 24 : c.shown;
  paintShots(d, c);
}
function paintShots(d, c) {
  const items = c.list.slice(0, c.shown).map((s) => h("a", { class: "shot", href: s.url, target: "_blank", rel: "noopener noreferrer", title: fmtTime(s.taken_at) },
    h("img", { src: s.url, loading: "lazy", alt: "Screenshot " + fmtTime(s.taken_at) }),
    h("span", {}, fmtTime(s.taken_at) + (s.app_label ? " · " + s.app_label : ""))));
  c.el.replaceChildren(...items);
  if (!items.length) c.el.append(h("p", { class: "muted sm" }, "No screenshots yet."));
}
async function setShots(d, m) { act("Screenshot timing", () => api(`/api/devices/${d.id}/screenshots`, "PUT", { interval_minutes: m })); }
async function deleteShots(d) {
  if (!confirm("Delete all saved screenshots for this phone now?")) return;
  try { const r = await api(`/api/devices/${d.id}/screenshots`, "DELETE"); toast(`${r.deleted} screenshots deleted`); if (shotCache[d.id]) shotCache[d.id].key = ""; await refresh(); }
  catch (err) { toast(err.message, true); }
}
function screenshotSection(d) {
  const sc = d.screenshots, kids = [h("h3", {}, "Screenshots")];
  kids.push(h("p", { class: "muted sm" }, sc.interval_minutes
    ? `A screenshot is taken about every ${sc.interval_minutes} min while the phone's screen is on. They are kept ${sc.retention_days} days, then deleted. The phone shows a notification and keeps its own list of everything sent.`
    : "Automatic screenshots are off."));
  const seg = h("div", { class: "seg two" });
  for (const [label, m] of [["Off", 0], ["Every 2 min", 2], ["Every 5 min", 5], ["Every 15 min", 15]])
    seg.append(h("button", { class: sc.interval_minutes === m ? "on" : "", onclick: () => setShots(d, m) }, label));
  kids.push(seg);
  kids.push(h("p", { class: "sm" }, `${sc.count} saved${sc.last ? " · latest " + ago(sc.last) : ""}`));
  const c = shotCache[d.id];
  if (c) kids.push(c.el);
  if (c && c.list.length > c.shown) kids.push(h("button", { class: "secondary", onclick: () => { c.shown += 24; paintShots(d, c); render(); } }, "Show more"));
  if (sc.count) kids.push(h("button", { class: "ghost sm", onclick: () => deleteShots(d) }, "Delete all screenshots"));
  return h("div", {}, kids);
}

function browserSection(d) {
  const dr = draftFor(d);
  const mark = () => { dr.dirty = true; render(); };
  const radio = (value, label) => h("label", { class: "radio" },
    h("input", { type: "radio", name: `m${d.id}`, checked: dr.mode === value, onchange: () => { dr.mode = value; mark(); } }), label);
  const kids = [h("h3", {}, "Browsers"), radio("off", "No browser restriction"), radio("allow_only", "Only allow these browsers")];
  if (dr.mode === "allow_only") {
    const grid = h("div", { class: "checks" });
    for (const b of state.catalog)
      grid.append(h("label", { class: "check" },
        h("input", { type: "checkbox", checked: dr.allowed.has(b.key),
          onchange: (e) => { e.target.checked ? dr.allowed.add(b.key) : dr.allowed.delete(b.key); mark(); } }), b.label));
    kids.push(grid);
    kids.push(h("p", { class: "muted sm" }, "Anything not ticked is closed when opened, after a short warning on the PC."));
  }
  const row = h("div", { class: "row" });
  row.append(h("button", { class: "secondary", onclick: () => { dr.mode = "allow_only"; dr.allowed = new Set(["chrome"]); mark(); } }, "Chrome only"));
  row.append(h("button", { class: "primary", disabled: !dr.dirty, onclick: () => saveBrowsers(d) }, dr.dirty ? "Save browser rules" : "Saved"));
  kids.push(row);
  return h("div", {}, kids);
}

function activitySection(d) {
  const entries = state.logs[d.id] || [];
  const ul = h("ul", { class: "log" });
  if (!entries.length) ul.append(h("li", { class: "muted" }, "Nothing yet."));
  for (const e of entries.slice(0, 8))
    ul.append(h("li", {}, h("time", {}, fmtTime(e.ts)), h("span", {}, `${e.actor}: ${e.action.replaceAll("_", " ")}${e.detail ? " — " + e.detail : ""}`)));
  return h("div", {}, h("h3", {}, "Recent activity"), ul);
}

function deviceCard(d) {
  return h("article", { class: "card" },
    h("div", { class: "dev-head" },
      h("div", {}, h("div", { class: "dev-name" }, d.name),
        h("div", { class: "dev-sub" }, `${d.hostname || "?"} · managed: ${d.managed_users.join(", ")}`)),
      statusPills(d)),
    applyBanner(d),
    ...(d.kind === "android"
      ? [phoneLiveSection(d), screenshotSection(d)]
      : [lockSection(d), adminSection(d), liveSection(d), browserSection(d)]),
    activitySection(d),
    h("div", { class: "row" }, h("button", { class: "ghost sm", onclick: () => removeDevice(d) }, "Remove device")));
}

function render() {
  $("devices").replaceChildren(...state.devices.map(deviceCard));
  $("empty").hidden = state.devices.length > 0;
}

async function refresh() {
  const r = await api("/api/devices");
  state.devices = r.devices;
  await Promise.all(r.devices.filter((d) => d.kind === "android").map((d) => loadShots(d)));
  await Promise.all(r.devices.map(async (d) => {
    try { state.logs[d.id] = (await api(`/api/audit?device_id=${d.id}&limit=8`)).entries; } catch (_) {}
  }));
  render();
}

async function start() {
  state.catalog = (await api("/api/browsers")).browsers;
  showDash(); await refresh();
  clearInterval(pollTimer);
  pollTimer = setInterval(() => refresh().catch(() => {}), 4000);
}

(async function boot() {
  try { state.user = (await api("/api/auth/me")).username; await start(); }
  catch (_) { showLogin(); }
})();
