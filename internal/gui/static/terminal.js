// The integrated terminal: the user's login shell in the project, in a
// drawer under the conversation (Cmd-J). Its output stays in the window;
// nothing of it goes to the model.
import { Terminal } from "./vendor/xterm.mjs";
import { FitAddon } from "./vendor/addon-fit.mjs";

const D = window.go && window.go.main && window.go.main.Desktop;
const tabs = new Map(); // id -> {term, fit, el, tab}
let current = null;
let listening = false;

const drawer = () => document.querySelector("#terminal");

function theme() {
  const css = getComputedStyle(document.documentElement);
  const v = (n) => css.getPropertyValue(n).trim();
  return { background: v("--code-bg"), foreground: v("--text"), cursor: v("--text"), selectionBackground: v("--accent-soft"), black: "#1c1c21", brightBlack: v("--text-3") };
}

function decode(b64) {
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

function listen() {
  if (listening) return;
  listening = true;
  window.runtime.EventsOn("term", (ev) => {
    const t = tabs.get(ev.id);
    if (!t) return;
    if (ev.exit) { t.term.write("\r\n\x1b[2m[the shell ended]\x1b[0m\r\n"); t.ended = true; return; }
    t.term.write(decode(ev.data));
  });
  new ResizeObserver(() => fitCurrent()).observe(drawer());
}

function fitCurrent() {
  const t = current && tabs.get(current);
  if (!t || drawer().classList.contains("hidden")) return;
  try {
    t.fit.fit();
    if (!t.ended) D.TermResize(current, t.term.cols, t.term.rows).catch(() => {});
  } catch (e) { /* not laid out yet */ }
}

function show(id) {
  current = id;
  for (const [k, t] of tabs) {
    t.el.classList.toggle("hidden", k !== id);
    t.tab.classList.toggle("on", k !== id ? false : true);
  }
  requestAnimationFrame(() => { fitCurrent(); const t = tabs.get(id); t && t.term.focus(); });
}

export async function newTerminal() {
  if (!D) return;
  listen();
  drawer().classList.remove("hidden");
  const host = document.createElement("div");
  host.className = "term-host";
  document.querySelector("#term-views").append(host);
  const term = new Terminal({ fontFamily: '"SF Mono", ui-monospace, Menlo, monospace', fontSize: 12.5, lineHeight: 1.2, cursorBlink: true, theme: theme(), scrollback: 3000, allowProposedApi: false });
  const fit = new FitAddon();
  term.loadAddon(fit);
  term.open(host);
  try { fit.fit(); } catch (e) { /* first layout */ }
  let id;
  try { id = await D.TermStart(term.cols || 80, term.rows || 20); } catch (e) { host.remove(); term.dispose(); throw e; }
  const tab = document.createElement("button");
  tab.className = "term-tab";
  tab.textContent = "Terminal " + id.slice(1);
  tab.addEventListener("click", () => show(id));
  const close = document.createElement("span");
  close.className = "term-x";
  close.textContent = "×";
  close.title = "Close";
  close.addEventListener("click", (e) => { e.stopPropagation(); closeTerminal(id); });
  tab.append(close);
  document.querySelector("#term-tabs").append(tab);
  term.onData((data) => D.TermWrite(id, data).catch(() => {}));
  tabs.set(id, { term, fit, el: host, tab });
  show(id);
}

export function closeTerminal(id) {
  const t = tabs.get(id);
  if (!t) return;
  D.TermClose(id).catch(() => {});
  t.term.dispose();
  t.el.remove();
  t.tab.remove();
  tabs.delete(id);
  if (current === id) {
    const next = [...tabs.keys()].pop();
    if (next) show(next);
    else { current = null; drawer().classList.add("hidden"); }
  }
}

export function toggleTerminal() {
  const d = drawer();
  if (!tabs.size) return newTerminal();
  d.classList.toggle("hidden");
  if (!d.classList.contains("hidden")) show(current || [...tabs.keys()][0]);
}

export function retheme() {
  for (const t of tabs.values()) t.term.options.theme = theme();
}

// The drawer's height follows its top edge.
export function initDrawer() {
  const grip = document.querySelector("#term-grip");
  let startY = 0, startH = 0;
  const move = (e) => {
    const h = Math.max(120, Math.min(window.innerHeight - 220, startH + (startY - e.clientY)));
    drawer().style.height = h + "px";
    fitCurrent();
  };
  grip.addEventListener("mousedown", (e) => {
    startY = e.clientY;
    startH = drawer().getBoundingClientRect().height;
    document.addEventListener("mousemove", move);
    document.addEventListener("mouseup", () => document.removeEventListener("mousemove", move), { once: true });
  });
  document.querySelector("#term-new").addEventListener("click", () => newTerminal());
  document.querySelector("#term-hide").addEventListener("click", () => drawer().classList.add("hidden"));
}
