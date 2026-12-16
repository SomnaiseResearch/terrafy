// Terrafy desktop interface. What the model or a tool wrote is put into
// the page as text nodes, never parsed as HTML.

import { toggleTerminal, newTerminal, retheme, initDrawer } from "./terminal.js";

const D = window.go && window.go.main && window.go.main.Desktop;
const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];

// ---------- Icons ----------

const ICONS = {
  plus: '<path d="M12 5v14M5 12h14"/>',
  search: '<circle cx="11" cy="11" r="6.5"/><path d="m20 20-4.2-4.2"/>',
  folder: '<path d="M3.5 7a1.5 1.5 0 0 1 1.5-1.5h4.2l2 2.3H19a1.5 1.5 0 0 1 1.5 1.5v8.2A1.5 1.5 0 0 1 19 19H5a1.5 1.5 0 0 1-1.5-1.5z"/>',
  settings: '<path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2"/><circle cx="9" cy="17" r="2"/>',
  sidebar: '<rect x="3.5" y="4.5" width="17" height="15" rx="2.5"/><path d="M9.5 4.5v15"/>',
  panel: '<rect x="3.5" y="4.5" width="17" height="15" rx="2.5"/><path d="M14.5 4.5v15"/>',
  more: '<circle cx="12" cy="5.5" r="1" fill="currentColor"/><circle cx="12" cy="12" r="1" fill="currentColor"/><circle cx="12" cy="18.5" r="1" fill="currentColor"/>',
  "chevron-right": '<path d="m9.5 6 6 6-6 6"/>',
  "chevron-down": '<path d="m6.5 9.5 5.5 5.5 5.5-5.5"/>',
  "arrow-up": '<path d="M12 19V5.5M6 11l6-6 6 6"/>',
  "arrow-down": '<path d="M12 5v13.5M6 13l6 6 6-6"/>',
  stop: '<rect x="7" y="7" width="10" height="10" rx="2.2"/>',
  branch: '<circle cx="7" cy="6" r="2"/><circle cx="7" cy="18" r="2"/><circle cx="17" cy="8" r="2"/><path d="M7 8v8M17 10c0 3.5-4 4-9.3 6.5"/>',
  cpu: '<rect x="6.5" y="6.5" width="11" height="11" rx="2"/><path d="M10 3v3.5M14 3v3.5M10 17.5V21M14 17.5V21M3 10h3.5M3 14h3.5M17.5 10H21M17.5 14H21"/>',
  x: '<path d="M6.5 6.5l11 11M17.5 6.5l-11 11"/>',
  check: '<path d="m5.5 12.5 4 4L18.5 7.5"/>',
  copy: '<rect x="8.5" y="8.5" width="11" height="11" rx="2"/><path d="M15.5 8.5V6.5a2 2 0 0 0-2-2h-7a2 2 0 0 0-2 2v7a2 2 0 0 0 2 2h2"/>',
  pencil: '<path d="M4.5 19.5h4l10.2-10.2a2 2 0 0 0 0-2.8l-1.2-1.2a2 2 0 0 0-2.8 0L4.5 15.5z"/><path d="m13.5 6.5 4 4"/>',
  shield: '<path d="M12 3.5 5 6.2v5.3c0 4.3 2.9 7.5 7 9 4.1-1.5 7-4.7 7-9V6.2z"/><path d="m9 12 2.2 2.2L15.5 10"/>',
  alert: '<path d="M10.3 4.8 3 17.5a2 2 0 0 0 1.7 3h14.6a2 2 0 0 0 1.7-3L13.7 4.8a2 2 0 0 0-3.4 0z"/><path d="M12 9.5v4.5M12 17v.2"/>',
  terminal: '<rect x="3.5" y="5" width="17" height="14" rx="2.2"/><path d="m7.5 10 2.5 2-2.5 2M12.5 15h4"/>',
  file: '<path d="M14 3.5H7a1.5 1.5 0 0 0-1.5 1.5v14A1.5 1.5 0 0 0 7 20.5h10a1.5 1.5 0 0 0 1.5-1.5V8z"/><path d="M14 3.5V8h4.5"/>',
  finder: '<rect x="3.5" y="4.5" width="17" height="15" rx="2.5"/><path d="M12 4.5v15M8.5 10v1.5M15.5 10v1.5M8.5 15.5c2 1.3 5 1.3 7 0"/>',
  trash: '<path d="M4.5 7h15M9.5 7V5a1.5 1.5 0 0 1 1.5-1.5h2A1.5 1.5 0 0 1 14.5 5v2M6.5 7l.8 12a1.5 1.5 0 0 0 1.5 1.5h6.4a1.5 1.5 0 0 0 1.5-1.5l.8-12"/>',
  play: '<path d="M8 5.5v13l10-6.5z"/>',
};

function icon(name, cls) {
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  s.setAttribute("viewBox", "0 0 24 24");
  s.setAttribute("class", "i" + (cls ? " " + cls : ""));
  s.innerHTML = ICONS[name] || "";
  return s;
}

function hydrateIcons(root = document) {
  for (const n of $$("[data-icon]", root)) {
    if (n.dataset.done) continue;
    n.dataset.done = "1";
    if (n.tagName === "I") n.replaceWith(icon(n.dataset.icon));
    else n.prepend(icon(n.dataset.icon));
  }
}

function el(tag, attrs = {}, ...children) {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k === "class") n.className = v;
    else if (k.startsWith("on")) n.addEventListener(k.slice(2), v);
    else n.setAttribute(k, v === true ? "" : String(v));
  }
  for (const c of children.flat()) {
    if (c === undefined || c === null || c === false) continue;
    n.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return n;
}

// ---------- Bridge ----------

async function api(path, body) {
  const out = await D.Call(body === undefined ? "GET" : "POST", path, body === undefined ? "" : JSON.stringify(body));
  return out ? JSON.parse(out) : null;
}

let toastTimer = 0;
function toast(text) {
  const t = $("#toast");
  t.textContent = text;
  t.classList.remove("hidden");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => t.classList.add("hidden"), 5000);
}

// ---------- Markdown ----------

function inline(text) {
  const out = [];
  const re = /(`[^`]+`)|(\*\*[^*]+\*\*)|(\*[^*\s][^*]*\*)|(\[[^\]]+\]\((https?:\/\/[^)\s]+)\))/;
  let rest = text;
  while (rest) {
    const m = rest.match(re);
    if (!m) { out.push(rest); break; }
    if (m.index > 0) out.push(rest.slice(0, m.index));
    const tok = m[0];
    if (m[1]) out.push(el("code", {}, tok.slice(1, -1)));
    else if (m[2]) out.push(el("strong", {}, ...inline(tok.slice(2, -2))));
    else if (m[3]) out.push(el("em", {}, ...inline(tok.slice(1, -1))));
    else out.push(el("a", { href: m[5], onclick: (e) => { e.preventDefault(); if (window.runtime) window.runtime.BrowserOpenURL(m[5]); } }, tok.slice(1, tok.indexOf("]("))));
    rest = rest.slice(m.index + tok.length);
  }
  return out;
}

function markdown(src) {
  const frag = document.createDocumentFragment();
  const lines = src.replace(/\r\n/g, "\n").split("\n");
  const sep = (s) => /^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$/.test(s);
  const cells = (s) => s.trim().replace(/^\||\|$/g, "").split("|").map((c) => c.trim());
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    if (/^\s*```/.test(line)) {
      const body = [];
      for (i++; i < lines.length && !/^\s*```/.test(lines[i]); i++) body.push(lines[i]);
      i++;
      const code = body.join("\n");
      frag.append(el("pre", {}, el("code", {}, code), el("button", { class: "icon-btn copy", title: "Copy", onclick: (e) => copyText(code, e.currentTarget) }, icon("copy"))));
      continue;
    }
    const h = line.match(/^(#{1,3})\s+(.*)$/);
    if (h) { frag.append(el("h" + h[1].length, {}, ...inline(h[2]))); i++; continue; }
    if (/^\s*>/.test(line)) {
      const b = [];
      while (i < lines.length && /^\s*>/.test(lines[i])) b.push(lines[i++].replace(/^\s*>\s?/, ""));
      frag.append(el("blockquote", {}, ...inline(b.join(" "))));
      continue;
    }
    if (line.includes("|") && i + 1 < lines.length && sep(lines[i + 1])) {
      const head = cells(line);
      const rows = [];
      for (i += 2; i < lines.length && lines[i].includes("|") && lines[i].trim(); i++) rows.push(cells(lines[i]));
      frag.append(el("table", {}, el("thead", {}, el("tr", {}, head.map((c) => el("th", {}, ...inline(c))))),
        el("tbody", {}, rows.map((r) => el("tr", {}, r.map((c) => el("td", {}, ...inline(c))))))));
      continue;
    }
    if (/^\s*([-*]|\d+\.)\s+/.test(line)) {
      const ordered = /^\s*\d/.test(line);
      const list = el(ordered ? "ol" : "ul");
      while (i < lines.length) {
        const m = lines[i].match(/^\s*([-*]|\d+\.)\s+(.*)$/);
        if (m) { list.append(el("li", {}, ...inline(m[2]))); i++; continue; }
        if (lines[i].trim() && /^\s{2,}/.test(lines[i]) && list.lastChild) { list.lastChild.append(" ", ...inline(lines[i].trim())); i++; continue; }
        break;
      }
      frag.append(list);
      continue;
    }
    if (!line.trim()) { i++; continue; }
    const p = [];
    while (i < lines.length && lines[i].trim() && !/^(#{1,3}\s|\s*```|\s*>|\s*([-*]|\d+\.)\s)/.test(lines[i])) p.push(lines[i++]);
    frag.append(el("p", {}, ...inline(p.join(" "))));
  }
  return frag;
}

function diffView(diff) {
  const box = el("div", { class: "diff" });
  for (const line of (diff || "").replace(/\n$/, "").split("\n")) {
    let c = "";
    if (line.startsWith("+++") || line.startsWith("---")) c = "m";
    else if (line.startsWith("+")) c = "a";
    else if (line.startsWith("-")) c = "d";
    else if (line.startsWith("@@")) c = "h";
    box.append(el("div", { class: c }, line || " "));
  }
  return box;
}

async function copyText(text, btn) {
  try {
    await navigator.clipboard.writeText(text);
    if (btn) { btn.replaceChildren(icon("check")); setTimeout(() => btn.replaceChildren(icon("copy")), 1200); }
  } catch (e) { toast("Copy failed: " + e.message); }
}

function ago(unix) {
  if (!unix) return "";
  const s = Math.max(0, Date.now() / 1000 - unix);
  if (s < 60) return "now";
  if (s < 3600) return Math.floor(s / 60) + "m";
  if (s < 86400) return Math.floor(s / 3600) + "h";
  if (s < 86400 * 7) return Math.floor(s / 86400) + "d";
  return new Date(unix * 1000).toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

function duration(ms) {
  const s = Math.round(ms / 1000);
  if (s < 60) return s + "s";
  const m = Math.floor(s / 60);
  return m + "m " + String(s % 60).padStart(2, "0") + "s";
}

// ---------- State ----------

const S = {
  busy: false,
  info: {},
  project: null,      // root of the open project
  session: null,      // id of the open conversation
  projects: [],
  turn: null,         // the turn being received
  changes: new Map(), // path -> {added, removed, created, diffs}
  todos: [],
  gate: null,         // latest gate round: {stages: Map, status, text, log}
  follow: true,
  theme: "dark",
};

const scroller = $("#scroller");
const turns = $("#turns");

function atBottom() { return scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < 80; }
function stick() { if (S.follow) requestAnimationFrame(() => { scroller.scrollTop = scroller.scrollHeight; }); }
scroller.addEventListener("scroll", () => {
  S.follow = atBottom();
  $("#latest").classList.toggle("hidden", S.follow || !S.turn);
});
$("#latest").addEventListener("click", () => { S.follow = true; stick(); $("#latest").classList.add("hidden"); });

// ---------- Turns ----------

// A turn: the user's message, then what the agent wrote and did, in order.
// While it runs, a Working line follows the last item; when it ends,
// everything but the final answer folds under Worked for.
function newTurn(text, replay) {
  finishTurn();
  $("#start").classList.add("hidden");
  const root = el("div", { class: "turn" });
  const flow = el("div", { class: "flow" });
  root.append(el("div", { class: "you" }, text), flow);
  turns.append(root);
  S.turn = { root, flow, items: [], text: null, group: null, steps: new Map(), count: 0, failed: 0,
    start: Date.now(), replay, live: null, changes: new Map(), gate: null, done: false, timer: 0 };
  if (text && $("#bar-title").textContent === "New conversation") setTitle(text);
  S.follow = true;
  stick();
  return S.turn;
}

function currentTurn() { return S.turn || newTurn("", true); }

function liveLine(t) {
  if (t.replay || t.done) return;
  if (!t.live) {
    t.live = el("div", { class: "work-line live" }, el("span", { class: "lbl" }, "Working"), el("span", { class: "time" }));
    t.root.append(t.live);
    t.timer = setInterval(() => updateLive(t), 1000);
  } else {
    t.root.append(t.live); // keep it last
  }
  updateLive(t);
}

function updateLive(t) {
  if (!t.live) return;
  const last = t.lastTitle ? "Working · " + t.lastTitle : "Working";
  $(".lbl", t.live).textContent = last;
  $(".time", t.live).textContent = "· " + duration(Date.now() - t.start);
}

function textSegment(t) {
  if (!t.text) {
    const node = el("div", { class: "answer" });
    t.text = { node, src: "" };
    t.group = null;
    t.items.push({ kind: "text", node });
    t.flow.append(node);
  }
  return t.text;
}

// Streaming text is drawn once per frame; every segment that changed is
// drawn, and finishing a turn draws what is still pending.
const dirty = new Set();
let frame = 0;
function flushText() {
  if (frame) { cancelAnimationFrame(frame); frame = 0; }
  for (const seg of dirty) seg.node.replaceChildren(markdown(seg.src));
  dirty.clear();
}
function appendText(chunk) {
  const t = currentTurn();
  const seg = textSegment(t);
  seg.src += chunk;
  dirty.add(seg);
  if (!frame) frame = requestAnimationFrame(() => { frame = 0; flushText(); stick(); });
}

function stepGroup(t) {
  if (!t.group) {
    const list = el("div", { class: "work hidden" });
    const line = el("button", { class: "work-line", onclick: () => { list.classList.toggle("hidden"); line.classList.toggle("open"); } },
      el("span", { class: "lbl" }, ""), el("span", { class: "time" }), icon("chevron-right", "chev"));
    const node = el("div", { class: "group" }, line, list);
    t.group = { node, line, list, start: Date.now(), n: 0 };
    t.items.push({ kind: "group", node });
    t.flow.append(node);
    t.text = null;
  }
  return t.group;
}

// A group of steps is named after its first step.
function refreshGroup(g, title) {
  if (title && (!g.title || g.n <= 1)) g.title = title;
  $(".lbl", g.line).textContent = (g.title || "Working") + (g.n > 1 ? " and " + (g.n - 1) + " more" : "");
  $(".time", g.line).textContent = g.ms >= 1000 ? "· " + duration(g.ms) : "";
}

function stepTitle(ev) {
  if (ev.action && ev.action.summary) return ev.action.summary;
  const i = ev.input || {};
  for (const k of ["description", "summary", "command", "path", "file_path", "dir", "query", "pattern", "url", "address"]) {
    if (typeof i[k] === "string" && i[k]) return i[k];
  }
  if (Array.isArray(i.expressions)) return "Evaluate " + i.expressions.join(", ");
  return ev.tool || "Step";
}

function step(ev) {
  const t = currentTurn();
  let s = t.steps.get(ev.callId);
  if (s) return s;
  const g = stepGroup(t);
  const st = el("span", { class: "st" }, el("span", { class: "spin" }));
  const title = el("span", { class: "title" }, ev.tool || "");
  const meta = el("span", { class: "meta" });
  const detail = el("div", { class: "detail hidden" });
  const row = el("button", { class: "step-row", onclick: () => detail.classList.toggle("hidden") }, st, title, meta);
  const node = el("div", { class: "step" }, row, detail);
  g.list.append(node);
  g.n++;
  t.count++;
  s = { node, st, title, meta, detail, tool: ev.tool, start: Date.now() };
  t.steps.set(ev.callId, s);
  refreshGroup(g, ev.tool);
  return s;
}

function stepStart(ev) {
  const s = step(ev);
  const title = stepTitle(ev);
  s.title.textContent = title;
  if (ev.action && ev.action.risk && ev.action.risk !== "normal") s.title.append(" ", el("span", { class: "risk " + ev.action.risk }, ev.action.risk));
  const t = currentTurn();
  t.lastTitle = title;
  if (t.group) refreshGroup(t.group, title);
  updateLive(t);
}

function stepProgress(ev) {
  const s = step(ev);
  const last = (ev.text || "").trim().split("\n").pop();
  if (last) s.meta.textContent = last.slice(0, 120);
}

function stepEnd(ev) {
  const s = step(ev);
  const r = ev.result || {};
  const t = currentTurn();
  s.st.replaceChildren(r.isError ? icon("x", "bad") : icon("check", "ok"));
  s.meta.textContent = r.summary || "";
  if (r.isError) { s.node.classList.add("fail"); t.failed++; }
  if (t.group) { t.group.ms = Date.now() - t.group.start; refreshGroup(t.group); }
  s.detail.replaceChildren();
  const d = r.display;
  if (d && d.Diff !== undefined) {
    s.detail.append(diffView(d.Diff));
    track(t, d);
  } else if (d && d.Analysis) {
    s.detail.append(planBox(d));
  } else if (d && Array.isArray(d.Items)) {
    setTodos(d.Items);
    s.detail.append(el("pre", { class: "code" }, r.content || ""));
  } else if (d && d.Command !== undefined) {
    s.detail.append(el("pre", { class: "code" }, "$ " + d.Command + "\n" + (d.Output || "") + (d.ExitCode ? "\n(exit " + d.ExitCode + ")" : "")));
  } else if (r.content) {
    s.detail.append(el("pre", { class: "code" }, r.content));
  }
}

function planBox(d) {
  const a = d.Analysis || {};
  const head = el("div", { class: "plan-head" });
  const sym = { create: "+", update: "~", replace: "±", delete: "−", move: "→", import: "↓" };
  for (const k of ["create", "update", "replace", "delete", "move", "import"]) {
    if (a[k]) head.append(el("span", { class: "count " + (k === "import" ? "create" : k) }, sym[k] + a[k] + " " + k));
  }
  if (!head.childNodes.length) head.append(el("span", { class: "count" }, "No changes"));
  const rows = (a.changes || []).filter((c) => c.action !== "no-op" && c.action !== "read").slice(0, 80).map((c) =>
    el("tr", {}, el("td", {}, el("span", { class: "count " + c.action }, c.action)), el("td", { class: "addr" }, c.address),
      el("td", {}, el("span", { class: "risk " + (c.risk || "low") }, c.risk || "low")), el("td", { class: "why" }, c.reason || (c.notes || []).join("; "))));
  const box = el("div", { class: "plan-box" }, head);
  if (rows.length) box.append(el("table", {}, el("tbody", {}, rows)));
  return box;
}

function noteInTurn(text, level) {
  const t = currentTurn();
  if (level === "error" || level === "warn") {
    const node = el("div", { class: "notice " + level }, icon("alert"), el("span", {}, text));
    t.items.push({ kind: "note", node });
    t.flow.append(node);
    t.text = null;
    t.group = null;
  } else {
    const g = stepGroup(t);
    g.list.append(el("div", { class: "step" }, el("div", { class: "text" }, text)));
  }
  if (!t.done && !t.replay) liveLine(t);
}

function finishTurn(stopped) {
  const t = S.turn;
  if (!t || t.done) return;
  t.done = true;
  clearInterval(t.timer);
  if (t.live) { t.live.remove(); t.live = null; }
  flushText();
  // The final answer is the last text; the rest folds.
  const last = t.items.length && t.items[t.items.length - 1].kind === "text" ? t.items[t.items.length - 1] : null;
  const fold = t.items.filter((x) => x !== last);
  if (fold.length) {
    const list = el("div", { class: "work hidden" });
    for (const x of fold) {
      if (x.kind === "text") x.node.classList.add("dim");
      if (x.kind === "group") { $(".work", x.node).classList.remove("hidden"); x.node.firstChild.classList.add("open"); }
      list.append(x.node);
    }
    const ms = Date.now() - t.start;
    const label = (t.replay ? "Worked" : "Worked for " + duration(ms)) + (t.count ? " · " + t.count + (t.count === 1 ? " step" : " steps") : "");
    const line = el("button", { class: "work-line", onclick: () => { list.classList.toggle("hidden"); line.classList.toggle("open"); } },
      el("span", { class: "lbl" }, label), t.failed ? el("span", { class: "fail" }, "· " + t.failed + " failed") : null,
      stopped ? el("span", { class: "fail" }, "· stopped") : null, icon("chevron-right", "chev"));
    t.flow.prepend(line, list);
  }
  // What the turn changed, and what the gate said last.
  const chips = el("div", { class: "chips" });
  if (t.changes.size) {
    let add = 0, rem = 0;
    for (const c of t.changes.values()) { add += c.added; rem += c.removed; }
    chips.append(el("button", { class: "chip", onclick: () => openPanel("changes") }, icon("pencil"),
      t.changes.size + (t.changes.size === 1 ? " file changed " : " files changed "), el("span", { class: "plus" }, "+" + add), el("span", { class: "minus" }, "−" + rem)));
  }
  if (t.gate) {
    const pass = t.gate.status === "pass";
    chips.append(el("button", { class: "chip " + (pass ? "pass" : "warn"), onclick: () => openPanel("gate") }, icon(pass ? "shield" : "alert"),
      pass ? "Quality gate passed" : "Quality gate: " + (t.gate.text || "findings")));
  }
  if (chips.childNodes.length) t.flow.append(chips);
  if (last) {
    const src = last.node;
    t.flow.append(el("div", { class: "msg-actions" },
      el("button", { class: "icon-btn", title: "Copy answer", onclick: (e) => copyText(src.innerText, e.currentTarget) }, icon("copy")),
      t.replay ? null : el("span", {}, new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }))));
  }
  S.turn = null;
  stick();
}

// ---------- Changes, gate, tasks ----------

function track(t, d) {
  for (const map of [t.changes, S.changes]) {
    const c = map.get(d.Path) || { added: 0, removed: 0, created: false, diffs: [] };
    c.added += d.Added || 0;
    c.removed += d.Removed || 0;
    c.created = c.created || !!d.Created;
    if (map === S.changes) c.diffs.push(d.Diff);
    map.set(d.Path, c);
  }
  renderChanges();
}

function renderChanges() {
  const box = $("#p-changes");
  box.replaceChildren();
  $("#n-changes").textContent = S.changes.size ? String(S.changes.size) : "";
  if (!S.changes.size) { box.append(el("div", { class: "empty-note" }, "Files the agent changes in this conversation show here, with their diffs.")); return; }
  let add = 0, rem = 0;
  for (const c of S.changes.values()) { add += c.added; rem += c.removed; }
  box.append(el("div", { class: "summary-line" }, el("span", {}, S.changes.size + (S.changes.size === 1 ? " file changed " : " files changed "), el("span", { class: "ok" }, "+" + add), " ", el("span", { class: "bad" }, "−" + rem)),
    el("button", { class: "undo-btn", title: "Put back the files the last turn changed", onclick: undoTurn }, "Undo last turn")));
  for (const [path, c] of [...S.changes.entries()].sort()) {
    const f = el("div", { class: "file" });
    const diff = el("div", { class: "diff" });
    for (const d of c.diffs) for (const n of diffView(d).childNodes) diff.append(n.cloneNode(true));
    f.append(el("button", { class: "file-head", style: "width:100%", onclick: () => f.classList.toggle("folded") },
      icon("file"), el("span", { class: "path" }, path), c.created ? el("span", { class: "tag" }, "new") : null,
      el("span", { class: "plus" }, "+" + c.added), el("span", { class: "minus" }, "−" + c.removed)), diff);
    box.append(f);
  }
}

async function undoTurn() {
  if (S.busy) { toast("Stop the turn first."); return; }
  try { await api("/api/undo", {}); } catch (e) { toast(e.message); }
}

function undone(ev) {
  const files = (ev.restored || []).concat(ev.removed || []);
  for (const f of files) S.changes.delete(f);
  renderChanges();
  const parts = [];
  if ((ev.restored || []).length) parts.push("restored " + ev.restored.join(", "));
  if ((ev.removed || []).length) parts.push("removed " + ev.removed.join(", "));
  const node = el("div", { class: "notice" }, icon("check"), el("span", {}, "Undid the last turn's changes: " + parts.join("; ") + "."));
  turns.append(node);
  stick();
}

// ---------- Files ----------

let filesDir = "";
async function showFiles(dir) {
  filesDir = dir || "";
  const box = $("#p-files");
  box.replaceChildren(el("div", { class: "empty-note" }, "Reading..."));
  try {
    const list = await api("/api/files?dir=" + encodeURIComponent(filesDir));
    box.replaceChildren(crumbs(filesDir));
    if (filesDir) box.append(el("button", { class: "entry", onclick: () => showFiles(filesDir.split("/").slice(0, -1).join("/")) }, icon("folder"), ".."));
    for (const f of list) {
      box.append(el("button", { class: "entry", onclick: () => (f.dir ? showFiles(f.path) : showFile(f.path)) },
        icon(f.dir ? "folder" : "file"), el("span", {}, f.name), f.dir ? null : el("span", { class: "size" }, size(f.size))));
    }
    if (!list.length) box.append(el("div", { class: "empty-note" }, "Empty folder."));
  } catch (e) { box.replaceChildren(el("div", { class: "empty-note" }, e.message)); }
}

function crumbs(path) {
  const parts = path ? path.split("/") : [];
  const box = el("div", { class: "crumbs" }, el("button", { onclick: () => showFiles("") }, (S.project || "").split("/").pop() || "project"));
  parts.forEach((p, i) => box.append("/", el("button", { onclick: () => showFiles(parts.slice(0, i + 1).join("/")) }, p)));
  return box;
}

async function showFile(path) {
  const box = $("#p-files");
  try {
    const f = await api("/api/file?path=" + encodeURIComponent(path));
    const rows = f.content.replace(/\n$/, "").split("\n").map((line, i) => el("tr", {}, el("td", { class: "n" }, String(i + 1)), el("td", { class: "c" }, line || " ")));
    box.replaceChildren(el("div", { class: "viewer-head" },
      el("button", { class: "icon-btn", title: "Back", onclick: () => showFiles(filesDir) }, icon("chevron-right")),
      el("span", { class: "path" }, path),
      el("button", { class: "icon-btn", title: "Copy", onclick: (e) => copyText(f.content, e.currentTarget) }, icon("copy")),
      el("button", { class: "icon-btn", title: "Mention in the message", onclick: () => mention(path) }, icon("plus"))),
      el("div", { class: "viewer" }, el("table", {}, el("tbody", {}, rows))));
    $(".viewer-head .icon-btn .i", box).style.transform = "rotate(180deg)";
  } catch (e) { toast(e.message); }
}

function size(n) {
  if (!n) return "";
  if (n < 1024) return n + " B";
  if (n < 1024 * 1024) return (n / 1024).toFixed(1) + " KB";
  return (n / 1024 / 1024).toFixed(1) + " MB";
}

function mention(path) {
  const v = input.value;
  input.value = (v && !/\s$/.test(v) ? v + " " : v) + "@" + path + " ";
  grow();
  input.focus();
}

// ---------- Git ----------

async function showGit() {
  const box = $("#p-git");
  let st;
  try { st = await api("/api/git"); } catch (e) { box.replaceChildren(el("div", { class: "empty-note" }, e.message)); return; }
  box.replaceChildren();
  if (!st.repo) { box.append(el("div", { class: "empty-note" }, "This project is not a Git repository.")); $("#n-git").textContent = ""; return; }
  $("#n-git").textContent = st.files.length ? String(st.files.length) : "";
  box.append(el("div", { class: "git-head" }, icon("branch"), el("b", {}, st.branch || "(no branch)"), st.ahead ? el("span", { class: "ahead" }, st.ahead) : null,
    el("button", { class: "icon-btn refresh", title: "Refresh", onclick: showGit }, icon("arrow-down"))));
  const staged = st.files.filter((f) => f.index && f.index !== "?");
  const changed = st.files.filter((f) => f.worktree);
  if (!st.files.length) box.append(el("div", { class: "empty-note" }, "Nothing to commit: the working tree is clean."));
  const group = (title, files, isStaged) => {
    if (!files.length) return;
    const all = el("button", { class: "icon-btn small", title: isStaged ? "Unstage all" : "Stage all", onclick: () => stage(files.map((f) => f.path), isStaged) }, icon(isStaged ? "x" : "plus"));
    box.append(el("div", { class: "git-group" }, el("span", {}, title + " · " + files.length), all));
    for (const f of files) {
      const code = isStaged ? f.index : f.worktree;
      const diffBox = el("div", { class: "git-diff hidden" });
      const row = el("div", { class: "git-row", onclick: async (e) => {
        if (e.target.closest(".icon-btn")) return;
        if (!diffBox.classList.contains("hidden")) { diffBox.classList.add("hidden"); return; }
        try {
          const d = await api("/api/git/diff?staged=" + (isStaged ? "1" : "0") + "&path=" + encodeURIComponent(f.path));
          diffBox.replaceChildren(diffView(d.diff || "(no textual change)"));
          diffBox.classList.remove("hidden");
        } catch (x) { toast(x.message); }
      } }, el("span", { class: "st " + code }, code === "?" ? "U" : code), el("span", { class: "p", title: f.path }, f.path),
        el("button", { class: "icon-btn small", title: isStaged ? "Unstage" : "Stage", onclick: () => stage([f.path], isStaged) }, icon(isStaged ? "x" : "plus")));
      box.append(row, diffBox);
    }
  };
  group("Staged", staged, true);
  group("Changes", changed, false);
  if (st.files.length) {
    const msg = el("textarea", { placeholder: "Commit message" });
    box.append(el("div", { class: "commit-box" }, msg, el("div", { class: "row" },
      el("span", {}, staged.length ? staged.length + " staged" : "Stage files to commit them"),
      el("button", { class: "btn primary", onclick: async () => {
        if (!staged.length) { toast("Stage the files to commit first."); return; }
        try { const r = await api("/api/git/commit", { message: msg.value }); toast(r.output.split("\n")[0]); showGit(); loadInfo(); } catch (x) { toast(x.message); }
      } }, "Commit"))));
  }
}

async function stage(paths, unstage) {
  try { await api("/api/git/stage", { paths, unstage }); showGit(); } catch (e) { toast(e.message); }
}

function setTodos(items) {
  S.todos = items || [];
  const box = $("#p-tasks");
  box.replaceChildren();
  if (!S.todos.length) box.append(el("div", { class: "empty-note" }, "For work with several steps the agent keeps a task list here."));
  for (const t of S.todos) box.append(el("div", { class: "todo " + t.status }, el("span", { class: "box" }, t.status === "completed" ? icon("check") : null), el("span", { class: "t" }, t.content)));
  const done = S.todos.filter((t) => t.status === "completed").length;
  $("#n-tasks").textContent = S.todos.length ? done + "/" + S.todos.length : "";
}

const stageOrder = ["schema", "validate", "plan", "standards", "structure", "scan", "deploy", "callers"];

function gateEvent(ev) {
  const t = currentTurn();
  if (!S.gate || S.gate.closed) {
    S.gate = { stages: new Map(), status: "running", text: "", log: [], closed: false };
    const g = stepGroup(t);
    const stagesBox = el("div", { class: "stages" });
    const st = el("span", { class: "st" }, el("span", { class: "spin" }));
    const meta = el("span", { class: "meta" }, "checking");
    const detail = el("div", { class: "detail" }, stagesBox);
    const row = el("button", { class: "step-row", onclick: () => detail.classList.toggle("hidden") }, st, el("span", { class: "title" }, "Quality gate"), meta);
    g.list.append(el("div", { class: "step" }, row, detail));
    g.n++;
    refreshGroup(g, "Quality gate");
    S.gate.view = { st, meta, stagesBox };
    t.lastTitle = "Quality gate";
    updateLive(t);
  }
  const G = S.gate;
  if (ev.stage === "done") {
    G.status = ev.status;
    G.text = ev.text || "";
    G.closed = true;
    G.view.st.replaceChildren(ev.status === "pass" ? icon("check", "ok") : icon("alert", "bad"));
    G.view.meta.textContent = ev.status === "pass" ? "passed" : (ev.text || "findings");
    t.gate = { status: ev.status, text: ev.text };
    $("#n-gate").textContent = ev.status === "pass" ? "✓" : "!";
  } else {
    G.stages.set(ev.stage, ev);
    const order = (n) => { const i = stageOrder.indexOf(n); return i < 0 ? 99 : i; };
    G.view.stagesBox.replaceChildren(...[...G.stages.values()].sort((a, b) => order(a.stage) - order(b.stage)).map((s) =>
      el("span", { class: "stage " + s.status }, s.status === "running" ? el("span", { class: "spin" }) : null, s.stage,
        s.text && s.status !== "pass" && s.status !== "running" ? " · " + s.text : "")));
  }
  G.log.push(ev);
  renderGate();
}

function renderGate() {
  const box = $("#p-gate");
  box.replaceChildren();
  const G = S.gate;
  if (!G) { box.append(el("div", { class: "empty-note" }, "The quality gate runs when a turn changed Terraform files: schema, validate, a virtual plan, standards, structure and scanners.")); return; }
  box.append(el("div", { class: "summary-line" }, el("b", {}, G.status === "pass" ? "Passed" : G.status === "running" ? "Checking" : "Findings"), el("span", {}, G.text)));
  box.append(G.view.stagesBox.cloneNode(true));
  const log = G.log.filter((e) => e.text && e.stage !== "done").map((e) => e.stage.padEnd(10) + " " + e.status.padEnd(8) + " " + e.text).join("\n");
  if (log) box.append(el("pre", { class: "code", style: "margin-top:12px" }, log));
}

// ---------- Session panel and header ----------

function setTitle(text) {
  $("#bar-title").textContent = (text || "New conversation").replace(/\s+/g, " ").slice(0, 120);
}

async function loadInfo() {
  try {
    const i = await api("/api/info");
    S.info = i;
    $("#model-name").textContent = (i.model ? i.model.split("/").slice(1).join("/") || i.model : "Choose a model") + (i.effort ? " · " + i.effort : "");
    $("#model-btn").title = i.model || "Choose a model";
    $("#branch-name").textContent = i.branch || "no git";
    $("#target-chip").textContent = i.target === "cloud" ? "applies: cloud" : i.target === "sandbox" ? "applies: sandbox" : "plan only";
    $("#bar-project").textContent = i.root ? i.root.split("/").pop() : "";
    $("#set-model").textContent = i.model || "Choose";
    const usage = i.usage || {};
    $("#p-session").replaceChildren(el("dl", { class: "kv" }, ...[
      ["Project", i.root], ["Model", i.model], ["Applies", i.target], ["Terraform", i.terraform], ["Branch", i.branch],
      ["Scanners", (i.scanners || []).join(", ")], ["Cost", typeof i.cost === "number" ? "$" + i.cost.toFixed(i.cost < 1 ? 3 : 2) : ""],
      ["Tokens", usage.InputTokens ? (usage.InputTokens + (usage.CacheReadTokens || 0)).toLocaleString() + " in · " + (usage.OutputTokens || 0).toLocaleString() + " out" : ""],
      ["Version", i.version]].filter((kv) => kv[1]).flatMap(([k, v]) => [el("dt", {}, k), el("dd", {}, v)])));
    if (!S.busy && i.busy) setBusy(true);
  } catch (e) { /* no session yet */ }
}

function setBusy(b) {
  S.busy = b;
  const send = $("#send");
  send.classList.toggle("stop", b);
  send.replaceChildren(icon(b ? "stop" : "arrow-up"));
  send.title = b ? "Stop (Esc)" : "Send";
  $("#chint").textContent = b ? "Enter sends for the next turn · Esc stops" : "Enter sends · Shift+Enter new line";
  refreshSend();
}

function refreshSend() { $("#send").disabled = !S.busy && !$("#input").value.trim(); }

// ---------- Panel ----------

function openPanel(tab) {
  $("#panel").classList.remove("hidden");
  if (tab) selectTab(tab);
}
function selectTab(tab) {
  for (const b of $$("#seg button")) b.classList.toggle("on", b.dataset.tab === tab);
  for (const p of $$(".panel-body")) p.classList.toggle("hidden", p.dataset.body !== tab);
  if (tab === "files" && !$("#p-files").childNodes.length) showFiles("");
  if (tab === "git") showGit();
}
$("#seg").addEventListener("click", (e) => { const b = e.target.closest("button[data-tab]"); if (b) selectTab(b.dataset.tab); });
$("#panel-btn").addEventListener("click", () => $("#panel").classList.toggle("hidden"));
$("#panel-close").addEventListener("click", () => $("#panel").classList.add("hidden"));

// ---------- Sidebar ----------

function hideSidebar(hide) {
  $("#app").classList.toggle("side-hidden", hide);
  $("#sidebar-show").classList.toggle("hidden", !hide);
  pref("sidebar", hide ? "hidden" : "shown");
}
$("#sidebar-hide").addEventListener("click", () => hideSidebar(true));
$("#sidebar-show").addEventListener("click", () => hideSidebar(false));

async function loadProjects() {
  try { S.projects = (await D.Projects()) || []; } catch (e) { S.projects = []; }
  renderTree();
}

function renderTree() {
  const tree = $("#tree");
  tree.replaceChildren();
  if (!S.projects.length) { tree.append(el("div", { class: "conv-empty" }, "Open a folder with Terraform code.")); return; }
  for (const p of S.projects) {
    const node = el("div", { class: "proj" });
    node.append(el("div", { class: "proj-row", title: p.root, onclick: () => newConversation(p.root) }, icon("folder"), el("span", {}, p.name),
      el("button", { class: "icon-btn small add", title: "New conversation in " + p.name, onclick: (e) => { e.stopPropagation(); newConversation(p.root); } }, icon("plus"))));
    const convs = p.sessions || [];
    if (!convs.length) node.append(el("div", { class: "conv-empty" }, "No conversations yet"));
    const shown = p.expanded ? convs : convs.slice(0, 6);
    for (const c of shown) {
      const on = S.project === p.root && S.session === c.id;
      node.append(el("div", { class: "conv" + (on ? " on" : ""), title: c.title, onclick: () => openConversation(p.root, c.id) },
        on && S.busy ? el("span", { class: "dot" }) : null, el("span", { class: "t" }, c.title || "Untitled"), el("span", { class: "when" }, ago(c.updated))));
    }
    if (convs.length > shown.length) node.append(el("button", { class: "more", onclick: () => { p.expanded = true; renderTree(); } }, "Show " + (convs.length - shown.length) + " more"));
    tree.append(node);
  }
}

// ---------- Opening projects and conversations ----------

function resetView() {
  if (S.turn) { clearInterval(S.turn.timer); S.turn = null; }
  turns.replaceChildren();
  S.changes.clear();
  S.gate = null;
  setTodos([]);
  renderChanges();
  renderGate();
  $("#p-files").replaceChildren();
  $("#n-gate").textContent = "";
  $("#start").classList.remove("hidden");
  setTitle("");
}

async function openConversation(root, id) {
  if (S.busy && !confirm("A turn is running. Leave it running in the background and switch?")) return;
  try {
    const r = await D.Open(root, id || "");
    if (r.status === "trust") return askTrust(r, root, id);
    if (r.status === "model") return askModelFirst(r, root, id);
    S.project = r.root;
    S.session = r.session;
    resetView();
    setBusy(false);
    $("#workin-name").textContent = r.root.split("/").pop();
    if (r.title) setTitle(r.title);
    await loadInfo();
    // What happened so far; a turn that still runs stays live.
    for (const ev of (await D.Backlog()) || []) receive(ev, true);
    if (S.info.busy && S.turn) {
      S.turn.replay = false;
      setBusy(true);
      liveLine(S.turn);
    } else {
      finishTurn();
    }
    loadProjects();
    $("#input").focus();
  } catch (e) { toast(e.message || String(e)); }
}

function newConversation(root) { return openConversation(root || S.project, ""); }

function askTrust(r, root, id) {
  const d = $("#trust");
  $("#trust-path").textContent = r.root;
  d.returnValue = "";
  d.onclose = async () => {
    if (d.returnValue !== "trust") return;
    await D.Trust(r.root);
    openConversation(root, id);
  };
  d.showModal();
}

let pendingModel = null;
function askModelFirst(r, root, id) {
  pendingModel = { root, id };
  modelRows = r.models || [];
  $("#models-filter").value = "";
  renderModels();
  $("#models").showModal();
}

async function chooseProject() {
  try {
    const dir = await D.ChooseProject();
    if (dir) await newConversation(dir);
  } catch (e) { toast(e.message || String(e)); }
}

// ---------- Models ----------

let modelRows = [];
async function openModels() {
  pendingModel = null;
  $("#models-list").replaceChildren(el("div", { class: "empty-note" }, "Asking your providers for their models..."));
  $("#models-filter").value = "";
  $("#models").showModal();
  try { modelRows = await api("/api/models"); renderModels(); } catch (e) { $("#models-list").replaceChildren(el("div", { class: "empty-note" }, e.message)); }
}

function renderModels() {
  const q = $("#models-filter").value.trim().toLowerCase();
  const box = $("#models-list");
  box.replaceChildren();
  let group = "";
  for (const m of modelRows) {
    if (q && !m.model.toLowerCase().includes(q) && !(m.name || "").toLowerCase().includes(q)) continue;
    const prov = m.model.split("/")[0];
    if (prov !== group) { box.append(el("div", { class: "group-head" }, prov)); group = prov; }
    const info = [m.context_window ? Math.round(m.context_window / 1000) + "k context" : "", m.input_price ? "$" + m.input_price + " / $" + m.output_price : ""].filter(Boolean).join(" · ");
    box.append(el("button", { type: "button", class: "row-btn" + (m.model === S.info.model ? " current" : ""), onclick: () => useModel(m.model) },
      el("span", {}, m.model.split("/").slice(1).join("/")), el("span", { class: "info" }, info)));
  }
  if (!box.childNodes.length) box.append(el("div", { class: "empty-note" }, modelRows.length ? "No model matches. Use typed model takes the text as provider/model." : "No provider has a key and no local server runs. Set a key, such as ANTHROPIC_API_KEY or OPENROUTER_API_KEY, and restart Terrafy."));
}

async function useModel(key) {
  if (!key) return;
  try {
    if (pendingModel) {
      await D.ChooseModel(key);
      const p = pendingModel;
      pendingModel = null;
      $("#models").close();
      return openConversation(p.root, p.id);
    }
    await api("/api/model", { model: key });
    $("#models").close();
    loadInfo();
  } catch (e) { toast(e.message || String(e)); }
}
$("#models-filter").addEventListener("input", renderModels);
$("#models-use").addEventListener("click", (e) => { e.preventDefault(); useModel($("#models-filter").value.trim()); });
$("#model-btn").addEventListener("click", (e) => {
  const efforts = S.info.efforts || [];
  if (!efforts.length) return openModels();
  const cur = S.info.effort || "";
  openMenu(e.currentTarget, [
    ...efforts.map((x) => ["check", "Reasoning: " + x + (x === cur ? "  (in use)" : ""), () => setEffort(x)]),
    "-", ["cpu", "Change model...", openModels]]);
});

async function setEffort(x) {
  try { await api("/api/effort", { effort: x }); await loadInfo(); } catch (e) { toast(e.message); }
}
$("#set-model").addEventListener("click", () => { $("#settings").close(); openModels(); });

// ---------- Approvals and questions ----------

let approvalId = null;
function showApproval(ev) {
  approvalId = ev.id;
  const risk = ev.risk || "normal";
  $("#approval-risk").className = "risk " + risk;
  $("#approval-risk").textContent = risk;
  $("#approval-title").textContent = ev.summary || "Allow " + ev.tool + "?";
  $("#approval-reasons").replaceChildren(...(ev.reasons || []).concat(ev.reason ? [ev.reason] : []).map((r) => el("li", {}, r)));
  $("#approval-preview").textContent = ev.preview || "";
  $("#approval-feedback").value = "";
  $("#approval-always").classList.toggle("hidden", !ev.always);
  const d = $("#approval");
  if (!d.open) d.showModal();
}
$("#approval").addEventListener("close", async () => {
  const id = approvalId;
  approvalId = null;
  if (!id) return;
  const v = $("#approval").returnValue;
  try { await api("/api/approve", { id, allow: v === "allow" || v === "always", always: v === "always", feedback: $("#approval-feedback").value.trim() }); }
  catch (e) { toast(e.message); }
});
$("#approval").addEventListener("keydown", (e) => {
  if (e.target.tagName === "TEXTAREA") return;
  const k = { y: "allow", a: "always", n: "deny" }[e.key.toLowerCase()];
  if (k) { e.preventDefault(); $("#approval").close(k); }
});

let questionId = null;
function showQuestion(ev) {
  questionId = ev.id;
  $("#question-text").textContent = ev.text || "";
  $("#question-free").value = "";
  $("#question-options").replaceChildren(...(ev.options || []).map((o) =>
    el("button", { type: "button", onclick: () => { $("#question-free").value = o; $("#question").close("answer"); } }, o)));
  if (!$("#question").open) $("#question").showModal();
}
$("#question").addEventListener("close", async () => {
  const id = questionId;
  questionId = null;
  if (!id) return;
  const answer = $("#question").returnValue === "answer" ? $("#question-free").value.trim() : "";
  try { await api("/api/answer", { id, answer }); } catch (e) { toast(e.message); }
});

// ---------- Search ----------

function openSearch() {
  $("#search-input").value = "";
  renderSearch();
  $("#search").showModal();
  $("#search-input").focus();
}
function renderSearch() {
  const q = $("#search-input").value.trim().toLowerCase();
  const box = $("#search-results");
  box.replaceChildren();
  const actions = [["New conversation", () => newConversation()], ["Open project...", chooseProject], ["Choose model...", openModels], ["Settings", openSettings], ["Show changes", () => openPanel("changes")], ["Show quality gate", () => openPanel("gate")]];
  const hits = [];
  for (const p of S.projects) {
    if (!q || p.name.toLowerCase().includes(q)) hits.push(["Projects", p.name, p.root, () => newConversation(p.root)]);
    for (const c of p.sessions || []) if (!q || (c.title || "").toLowerCase().includes(q)) hits.push(["Conversations", c.title || "Untitled", p.name + " · " + ago(c.updated), () => openConversation(p.root, c.id)]);
  }
  for (const [name, fn] of actions) if (!q || name.toLowerCase().includes(q)) hits.push(["Actions", name, "", fn]);
  let group = "";
  for (const [g, name, info, fn] of hits.slice(0, 60)) {
    if (g !== group) { box.append(el("div", { class: "group-head" }, g)); group = g; }
    box.append(el("button", { type: "button", class: "row-btn", onclick: () => { $("#search").close(); fn(); } }, el("span", {}, name), el("span", { class: "info" }, info)));
  }
  const first = $(".row-btn", box);
  if (first) first.classList.add("sel");
}
$("#search-input").addEventListener("input", renderSearch);
$("#search-input").addEventListener("keydown", (e) => {
  const rows = $$("#search-results .row-btn");
  const i = rows.findIndex((r) => r.classList.contains("sel"));
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    e.preventDefault();
    const j = Math.max(0, Math.min(rows.length - 1, i + (e.key === "ArrowDown" ? 1 : -1)));
    rows.forEach((r, k) => r.classList.toggle("sel", k === j));
    rows[j] && rows[j].scrollIntoView({ block: "nearest" });
  } else if (e.key === "Enter") { e.preventDefault(); if (rows[i]) rows[i].click(); }
});

// ---------- Settings, theme ----------

function applyTheme(t) {
  S.theme = t;
  const dark = t === "dark" || (t === "system" && matchMedia("(prefers-color-scheme: dark)").matches);
  document.documentElement.dataset.theme = dark ? "dark" : "light";
  if (D && D.SetTheme) D.SetTheme(dark).catch(() => {});
  retheme();
  for (const b of $$("#set-theme button")) b.classList.toggle("on", b.dataset.theme === t);
}
matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => { if (S.theme === "system") applyTheme("system"); });
$("#set-theme").addEventListener("click", (e) => { const b = e.target.closest("button[data-theme]"); if (b) { applyTheme(b.dataset.theme); pref("theme", b.dataset.theme); } });
function openSettings() { $("#settings").showModal(); }
function pref(k, v) { if (D && D.SetPref) D.SetPref(k, v).catch(() => {}); }

// ---------- Menu ----------

function openMenu(anchor, items) {
  const m = $("#menu");
  m.replaceChildren(...items.map((it) => it === "-" ? el("hr") : el("button", { onclick: () => { closeMenu(); it[2](); } }, icon(it[0]), it[1])));
  const r = anchor.getBoundingClientRect();
  m.classList.remove("hidden");
  m.style.top = r.bottom + 6 + "px";
  m.style.left = Math.max(8, r.right - m.offsetWidth) + "px";
}
function closeMenu() { $("#menu").classList.add("hidden"); }
document.addEventListener("mousedown", (e) => { if (!e.target.closest("#menu") && !e.target.closest("#menu-btn")) closeMenu(); });
$("#menu-btn").addEventListener("click", (e) => {
  if (!$("#menu").classList.contains("hidden")) return closeMenu();
  openMenu(e.currentTarget, [
    ["plus", "New conversation", () => newConversation()],
    ["trash", "Clear this conversation", () => api("/api/clear", {}).catch((x) => toast(x.message))],
    "-",
    ["finder", "Show project in Finder", () => S.project && D.Reveal(S.project)],
    ["terminal", "Terminal", () => Promise.resolve(toggleTerminal()).catch((x) => toast(x.message || String(x)))],
    ["cpu", "Choose model...", openModels],
    ["panel", "Changes, gate and tasks", () => openPanel()],
  ]);
});

// ---------- Composer ----------

const input = $("#input");
function grow() { input.style.height = "auto"; input.style.height = Math.min(260, input.scrollHeight) + "px"; refreshSend(); }
input.addEventListener("input", grow);
input.addEventListener("keydown", (e) => {
  if (e.key === "Enter" && !e.shiftKey && !e.isComposing) { e.preventDefault(); send(); }
  if (e.key === "Escape" && S.busy) { e.preventDefault(); stop(); }
});
$("#composer").addEventListener("submit", (e) => { e.preventDefault(); S.busy && !input.value.trim() ? stop() : send(); });

async function send() {
  const text = input.value.trim();
  if (!text) return;
  if (!S.project) { toast("Open a project first."); return; }
  if (S.busy) { toast("Terrafy is still working. Stop the turn, or wait for it to finish."); return; }
  input.value = "";
  grow();
  try { await api("/api/prompt", { text }); setBusy(true); } catch (e) { input.value = text; grow(); toast(e.message); }
}
async function stop() { try { await api("/api/cancel", {}); } catch (e) { toast(e.message); } }

const ideas = [
  ["Explain this project", "Explain what this Terraform project deploys and how its root modules and modules fit together."],
  ["Secure an S3 bucket", "Create an S3 bucket for access logs with encryption, versioning, a lifecycle rule and no public access."],
  ["Refactor safely", "Move the resources of the root module into a module, and prove nothing is destroyed."],
  ["Check what is deployed", "Plan every root module and tell me what would change and why."],
];
$("#ideas").replaceChildren(...ideas.map(([t, p]) => el("button", { class: "idea", onclick: () => { input.value = p; grow(); input.focus(); } }, el("b", {}, t), p)));
$("#workin").addEventListener("click", (e) => openMenu(e.currentTarget, [...S.projects.slice(0, 8).map((p) => ["folder", p.name, () => newConversation(p.root)]), "-", ["plus", "Open another folder...", chooseProject]]));

// ---------- Events ----------

function receive(data, replay) {
  let ev;
  try { ev = typeof data === "string" ? JSON.parse(data) : data; } catch (e) { return; }
  try { handle(ev, replay); } catch (e) { console.error(e, ev); }
}

function handle(ev, replay) {
  switch (ev.kind) {
    case "user": newTurn(ev.text, replay); break;
    case "turnStart": if (!replay) { setBusy(true); liveLine(currentTurn()); } break;
    case "text": appendText(ev.text || ""); if (!replay) liveLine(currentTurn()); break;
    case "assistantDone": if (S.turn) S.turn.text = null; break;
    case "streamReset": if (S.turn && S.turn.text) { S.turn.text.src = ""; S.turn.text.node.replaceChildren(); } break;
    case "toolPending": step(ev); if (!replay) liveLine(currentTurn()); break;
    case "toolStart": stepStart(ev); break;
    case "toolProgress": stepProgress(ev); break;
    case "toolEnd": stepEnd(ev); break;
    case "gate": gateEvent(ev); break;
    case "notice": case "retry": case "compaction": noteInTurn(ev.text || ev.kind, ev.level); break;
    case "goal": noteInTurn((ev.achieved ? "Goal reached" : "Goal: round " + ev.round + " of " + ev.max) + (ev.text ? ": " + ev.text : ""), ev.achieved ? "" : "warn"); break;
    case "error": noteInTurn(ev.text || ev.error || "Something went wrong", "error"); break;
    case "usage": break;
    case "turnEnd": finishTurn(ev.stopReason === "canceled"); break;
    case "idle": if (replay) break; finishTurn(); setBusy(false); loadInfo(); loadProjects(); notifyDone(); if (!$("#p-git").classList.contains("hidden")) showGit(); break;
    case "approval": showApproval(ev); break;
    case "approved": if ($("#approval").open && approvalId === ev.id) { approvalId = null; $("#approval").close(); } break;
    case "question": showQuestion(ev); break;
    case "answered": if ($("#question").open && questionId === ev.id) { questionId = null; $("#question").close(); } break;
    case "cleared": resetView(); break;
    case "undone": undone(ev); break;
  }
}

function notifyDone() { if (document.hidden && D && D.Attention) D.Attention().catch(() => {}); }

// ---------- Keyboard ----------

document.addEventListener("keydown", (e) => {
  const mod = e.metaKey || e.ctrlKey;
  if (!mod) return;
  const k = e.key.toLowerCase();
  if (k === "n") { e.preventDefault(); newConversation(); }
  else if (k === "o") { e.preventDefault(); chooseProject(); }
  else if (k === "k") { e.preventDefault(); openSearch(); }
  else if (k === ",") { e.preventDefault(); openSettings(); }
  else if (k === "b") { e.preventDefault(); hideSidebar(!$("#app").classList.contains("side-hidden")); }
  else if (k === "j") { e.preventDefault(); toggleTerminal().catch?.((x) => toast(x.message)); }
});

// ---------- Boot ----------

async function boot() {
  hydrateIcons();
  initDrawer();
  setBusy(false);
  renderChanges();
  renderGate();
  setTodos([]);
  if (!D) {
    $("#start").replaceChildren(el("h1", {}, "Terrafy"), el("p", { class: "tagline" }, "Open this interface in the Terrafy app."));
    return;
  }
  window.runtime.EventsOn("terrafy", (data) => receive(data));
  window.runtime.EventsOn("desktop", (data) => {
    const ev = JSON.parse(data);
    if (ev.kind === "openProject") chooseProject();
    if (ev.kind === "newConversation") newConversation();
    if (ev.kind === "chooseModel") openModels();
    if (ev.kind === "settings") openSettings();
    if (ev.kind === "search") openSearch();
    if (ev.kind === "terminal") Promise.resolve(toggleTerminal()).catch((x) => toast(x.message || String(x)));
  });
  const st = await D.Start();
  const prefs = st.prefs || {};
  applyTheme(prefs.theme || "dark");
  if (prefs.sidebar === "hidden") hideSidebar(true);
  $("#set-version").textContent = "Terrafy " + st.version;
  await loadProjects();
  const first = st.project || (S.projects[0] && S.projects[0].root);
  if (first) await newConversation(first);
  else $("#workin-name").textContent = "a project";
  input.focus();
}

$("#attach-btn").addEventListener("click", async () => {
  try { for (const p of (await D.AttachFiles()) || []) mention(p); } catch (e) { toast(e.message); }
});
$("#nav-new").addEventListener("click", () => newConversation());
$("#nav-open").addEventListener("click", chooseProject);
$("#projects-add").addEventListener("click", chooseProject);
$("#nav-search").addEventListener("click", openSearch);
$("#nav-settings").addEventListener("click", openSettings);

boot();
