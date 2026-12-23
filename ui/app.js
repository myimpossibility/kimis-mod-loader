"use strict";
const $ = id => document.getElementById(id);
const el = (t, props = {}, ...kids) => {
  const n = Object.assign(document.createElement(t), props);
  n.append(...kids.filter(k => k != null && k !== false));
  return n;
};
const S = (t, a) => {
  const n = document.createElementNS("http://www.w3.org/2000/svg", t);
  for (const k in a) n.setAttribute(k, a[k]);
  return n;
};
const many = (n, one, more = one + "s") => `${n} ${n === 1 ? one : more}`;
const size = n => n > 1048576 ? (n / 1048576).toFixed(1) + " MB" : Math.max(1, Math.round(n / 1024)) + " KB";
const short = p => p.startsWith("Stage: ") ? p.slice(7) + " stage" : p.split("/").pop();

let st = { mods: [], meets: [], order: [] }, sel = null, view = "sky", cat = null;

async function api(path, body, raw) {
  const o = body === undefined ? {} : raw ? { method: "POST", body }
    : { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) };
  let r;
  try { r = await fetch("/api/" + path, o); }
  catch (e) { throw new Error("The loader has closed. Open it again from its icon."); }
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error((j.error || "Something went wrong").replace(/([^.])$/, "$1."));
  return j;
}
async function working(text, f) {
  $("work").querySelector("p").textContent = text;
  const t = setTimeout(() => $("work").hidden = false, 250);
  try { return await f(); } finally { clearTimeout(t); $("work").hidden = true; }
}
function say(lines) {
  lines = [].concat(lines).filter(Boolean);
  const n = $("notice");
  n.hidden = !lines.length;
  n.replaceChildren(el("div", {}, ...lines.map(l => el("p", { textContent: l }))),
    el("button", { className: "quiet", textContent: "Dismiss", onclick: () => { n.hidden = true; links(); } }));
}
const guard = f => async (...a) => { try { await f(...a); } catch (e) { say(e.message); } };

/* ---------------- constellations ---------------- */

function rng(s) {
  let h = 2166136261;
  for (const c of s) h = Math.imul(h ^ c.charCodeAt(0), 16777619);
  return () => { h = Math.imul(h ^ h >>> 15, 2246822507); h = Math.imul(h ^ h >>> 13, 3266489909); return ((h ^= h >>> 16) >>> 0) / 4294967296; };
}
/* The same mod always makes the same shape: its name places the stars, and a
   star is bigger the more it changes. */
function constellation(id, stars, ring) {
  const r = rng(id), W = 250, H = 170, pts = [];
  // a file with many changed shapes brings a few small companions with it
  const list = stars.slice().sort((a, b) => b.n - a.n).slice(0, 14);
  for (const s of list.slice()) for (let i = Math.floor(Math.log2(s.n) / 1.7); i > 0 && list.length < 15; i--) list.push({ path: s.path, small: 1, n: 1 });
  while (ring && list.length < 7) list.push({ path: "", small: 1, n: 1 });
  const gap = list.length > 9 ? 28 : 38;
  for (const s of list) {
    let best = null, far = -1;
    for (let i = 0; i < 40; i++) {
      // around a face, the stars keep to an orbit
      const t = r() * 6.283, o = .86 + r() * .16;
      const p = ring ? { x: W / 2 + Math.cos(t) * 116 * o, y: H / 2 + Math.sin(t) * 78 * o } : { x: 34 + r() * (W - 68), y: 24 + r() * (H - 48) };
      const d = Math.min(...pts.map(q => Math.hypot(p.x - q.x, p.y - q.y)), 999);
      if (d >= gap && pts.length) { best = p; break; }
      if (d > far) { far = d; best = p; }
    }
    pts.push({ ...best, r: s.small ? 1.3 + r() * 1.1 : Math.min(7.5, 3 + Math.log2(1 + s.n) * .5), s });
  }
  const svg = S("svg", { viewBox: `0 0 ${W} ${H}`, "aria-hidden": "true" });
  if (ring) { const a = p => Math.atan2(p.y - H / 2, p.x - W / 2); pts.sort((p, q) => a(p) - a(q)); }
  const inn = [0], out = pts.map((_, i) => i).slice(1);
  while (out.length) {
    let b = [Infinity];
    if (ring) b = [Math.hypot(pts[out[0] - 1].x - pts[out[0]].x, pts[out[0] - 1].y - pts[out[0]].y), out[0] - 1, out[0]];
    else for (const i of inn) for (const j of out) {
      const d = Math.hypot(pts[i].x - pts[j].x, pts[i].y - pts[j].y);
      if (d < b[0]) b = [d, i, j];
    }
    const [d, i, j] = b, a = pts[i], c = pts[j], g = 5;
    if (d > a.r + c.r + 2 * g) {
      const ux = (c.x - a.x) / d, uy = (c.y - a.y) / d;
      svg.append(S("line", { class: "l", x1: a.x + ux * (a.r + g), y1: a.y + uy * (a.r + g), x2: c.x - ux * (c.r + g), y2: c.y - uy * (c.r + g) }));
    }
    inn.push(j); out.splice(out.indexOf(j), 1);
  }
  for (const p of pts) {
    svg.append(S("circle", { class: "h", cx: p.x, cy: p.y, r: p.r * 4 }));
    svg.append(S("circle", { class: "s", cx: p.x, cy: p.y, r: p.r, "data-path": p.s.small ? "" : p.s.path.toLowerCase() }));
  }
  return svg;
}

/* ---------------- my mods ---------------- */

let part = "All";
const listed = l => l.map((p, i) => i ? p.toLowerCase().replace("ko ", "KO ") : p).join(", ");
/* Buttons that narrow either view to one kind of mod. */
function drawFilter() {
  if (view === "sets") { $("filter").hidden = true; return; }
  const from = view === "sky" ? st.mods : cat?.mods || [], n = p => from.filter(m => m.parts?.includes(p)).length;
  // the main kinds always have their place; the rest appear when there is one
  const have = (st.partOrder || []).filter((p, i) => i < 5 || p === "Maps" || n(p));
  if (part !== "All" && !have.includes(part)) part = "All";
  $("filter").hidden = !from.length;
  $("filter").replaceChildren(...[...have, "All"].map(p => {
    const b = el("button", { onclick: () => { part = p; drawFilter(); view === "sky" ? drawSky() : drawCat(); $("filter").querySelector("[aria-pressed=true]")?.focus(); } }, p, el("small", { textContent: p === "All" ? from.length : n(p) }));
    if (p !== "All" && !n(p)) b.className = "none";
    b.setAttribute("aria-pressed", p === part); return b;
  }));
}
const mod = id => st.mods.find(m => m.id === id);
const flip = guard(async m => { await api("toggle", { id: m.id, on: m.on ? "0" : "1" }); await load(); });
const toggle = m => {
  const b = el("button", { className: "sw", onclick: () => flip(m) });
  b.setAttribute("role", "switch"); b.setAttribute("aria-checked", m.on); b.setAttribute("aria-label", m.name);
  return b;
};
const loses = id => st.meets.filter(x => x.a === id && x.count);

/* A row of colors to choose from. */
function swatches(name, list, now, pick) {
  const box = el("div", { className: "swatches" });
  box.setAttribute("role", "radiogroup"); box.setAttribute("aria-label", "Color of " + name);
  list.forEach((c, i) => {
    const b = el("button", { className: "dot", title: c.name, onclick: () => c.name !== now && pick(c.name) });
    b.style.setProperty("--c", c.hex || "#8a8a92");
    b.setAttribute("role", "radio"); b.setAttribute("aria-label", c.name); b.setAttribute("aria-checked", c.name === now);
    b.tabIndex = c.name === now ? 0 : -1;
    b.onkeydown = e => {
      const d = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[e.key];
      if (d) { e.preventDefault(); e.stopPropagation(); pick(list[(i + d + list.length) % list.length].name); }
    };
    box.append(b);
  });
  return box;
}
const paint1 = guard(async (m, color) => {
  const inside = document.activeElement?.closest?.("#panel"), tile = !inside && document.activeElement?.closest?.(".mod");
  await api("color", { id: m.id, color });
  await load();
  if (tile) document.querySelector(`.mod[data-id="${CSS.escape(m.id)}"] [role=radio][aria-checked=true]`)?.focus();
  if (inside) document.querySelector('#panel [role=radio][aria-checked=true]')?.focus();
});

/* A mod's face: the picture its maker chose, or its own art, playing. */
function faceOf(m, when) {
  if (m.preview) return el("img", { className: "reel", src: "/api/preview?id=" + m.id + "&t=" + encodeURIComponent(m.preview + m.made), alt: "" });
  return m.faces?.length ? clipOf(m, 0, when, 3.5) : null;
}
const clipOf = (m, i, when, wait) => reel(m.faces[i], `/api/file?id=${m.id}&color=${encodeURIComponent(m.color || "")}&path=${encodeURIComponent(m.faces[i].file)}&t=${encodeURIComponent(m.made + m.faces[i].name)}`, m.faces[i].name, when, wait);

let making = false;
async function makeAll() {
  if (making) return;
  making = true;
  const failed = new Set();
  try {
    for (let m; (m = st.game && st.mods.find(x => !x.faced && !failed.has(x.id)));) {
      drawSky();
      try { await makeFaces(m); } catch (e) { failed.add(m.id); console.warn(e); }
      st = await api("state"); drawSky(); drawPanel();
    }
  } finally { making = false; }
}

function drawSky() {
  const f = $("field"), focus = document.activeElement?.closest?.(".mod")?.dataset.id, was = document.activeElement?.className;
  document.querySelector("#sky .empty")?.remove();
  const tile = m => {
    const pick = el("button", { className: "pick", onclick: () => choose(m.id === sel ? null : m.id) });
    const face = faceOf(m, () => m.on || m.id === sel || pick.matches(":hover,:focus-visible"));
    pick.append(constellation(m.id, m.stars, true));
    face ? pick.append(face) : !m.faced && making && pick.append(el("span", { className: "wait", textContent: "Drawing its face…" }));
    pick.setAttribute("aria-label", "Details of " + m.name);
    const over = m.on && loses(m.id).length;
    const sub = el("div", { className: "sub" }, m.off.length ? listed(m.parts.filter(p => !m.off.includes(p))) + " only" : m.colors ? `${m.color}, 1 of ${m.colors.length} colors` : m.parts.length > 1 ? listed(m.parts) : many(m.stars.length, "file"));
    if (over) sub.append(", ", el("em", { textContent: "partly covered" }));
    const dots = m.colors && swatches(m.name, m.colors, m.color, c => paint1(m, c));
    if (m.unnamed) sub.replaceChildren(el("button", { className: "nameit", textContent: "Give it a name", onclick: () => rename(m) }));
    const d = el("div", { className: "mod" + (m.on ? " on" : "") + (m.id === sel ? " sel" : "") },
      pick, el("div", { className: "tag" }, el("b", { textContent: m.name, title: m.name }), toggle(m)), sub, dots);
    d.dataset.id = m.id;
    d.style.setProperty("--dy", Math.round(rng(m.id + "y")() * 26) + "px");
    return d;
  };
  /* Sorted by what they are: sets of several kinds first, then each kind. */
  const group = (own, name) => { const g = el("div", { className: "group" }, name && el("h2", { textContent: name }), el("div", { className: "mods" }, ...own.map(tile))); g.style.setProperty("--n", name ? own.length : 99); return g; };
  const shown = st.mods.filter(m => part === "All" || m.parts.includes(part)), kids = [];
  if (part === "All") for (const p of ["Full sets", ...st.partOrder]) {
    const own = shown.filter(m => p === "Full sets" ? m.parts.length > 1 : m.parts.length === 1 && m.parts[0] === p);
    if (own.length) kids.push(group(own, p));
  } else if (shown.length) kids.push(group(shown));
  f.replaceChildren(...kids);
  if (focus) f.querySelector(`[data-id="${CSS.escape(focus)}"] .${was === "sw" ? "sw" : "pick"}`)?.focus();
  if (!st.mods.length) {
    $("sky").append(el("div", { className: "empty" }, lone(),
      el("h2", { textContent: "No mods yet" }),
      el("p", { textContent: "Drop a .kmod file or a KIS folder anywhere in this window, or pick something from the catalogue." }),
      el("button", { className: "go", textContent: "Open the catalogue", onclick: () => show("cat") })));
  }
  links();
}
function lone() {
  const s = S("svg", { viewBox: "0 0 120 120", "aria-hidden": "true" });
  s.append(S("path", { d: "M60 8 64 56 112 60 64 64 60 112 56 64 8 60 56 56Z", fill: "none", stroke: "#fff", "stroke-width": 1 }), S("circle", { cx: 60, cy: 60, r: 3, fill: "#ff2e3e" }));
  return s;
}

/* Lines from the chosen mod to others that share a game file with it. Red
   where one covers the other, white where both fit. */
function links() {
  const svg = $("links"), box = $("sky");
  svg.replaceChildren();
  if (view !== "sky") return;
  svg.setAttribute("width", box.clientWidth); svg.setAttribute("height", $("field").offsetHeight);
  const o = svg.getBoundingClientRect();
  const at = (id, path) => {
    const m = document.querySelector(`.mod[data-id="${CSS.escape(id)}"]`);
    const c = m && ([...m.querySelectorAll(".s")].find(s => s.dataset.path === path) || m.querySelector(".s"));
    if (!c) return null;
    const b = c.getBoundingClientRect();
    return [b.x + b.width / 2 - o.x, b.y + b.height / 2 - o.y];
  };
  for (const x of st.meets) {
    const mine = x.a === sel || x.b === sel;
    if (!mine) continue;
    const p = at(x.a, x.path), q = at(x.b, x.path);
    if (!p || !q) continue;
    const mx = (p[0] + q[0]) / 2, my = (p[1] + q[1]) / 2 - 34;
    svg.append(S("path", {
      d: `M${p} Q${mx} ${my} ${q}`, fill: "none", stroke: x.count ? "#ff2e3e" : "#fff",
      "stroke-opacity": .8, "stroke-width": 1, "stroke-dasharray": x.count ? "none" : "2 6",
    }));
  }
}

function choose(id) { sel = id; drawSky(); drawPanel(); links(); }

function drawPanel() {
  const p = $("panel"), m = mod(sel);
  p.hidden = !m || view !== "sky";
  if (p.hidden) return;
  const kids = [el("div", { className: "top" }, el("h2", { textContent: m.name }), toggle(m)),
    el("p", { className: "by", textContent: [m.author && "By " + m.author, m.modVersion && "version " + m.modVersion].filter(Boolean).join(", ") || "\u00a0" })];
  const face = faceOf(m);
  if (face) {
    const b = el("button", { className: "facebtn", onclick: () => openShowcase(m) }, face, el("span", { textContent: "Open showcase" }));
    kids.push(b);
  }
  if (m.colors) kids.push(el("div", { className: "wears" }, el("span", { textContent: m.color }), swatches(m.name, m.colors, m.color, c => paint1(m, c))));
  if (m.note) kids.push(el("p", { textContent: m.note }));
  if (m.layout) kids.push(el("h3", { textContent: "Changes the stage itself" }),
    el("div", { className: "meet red" }, el("p", { textContent: "This moves platforms, spawns or edges on your screen only. Switch it off before playing online." })));

  const meets = st.meets.filter(x => x.a === m.id || x.b === m.id);
  if (meets.length) {
    kids.push(el("h3", { textContent: "Shares files with" }));
    for (const x of meets) {
      const other = mod(x.a === m.id ? x.b : x.a), wins = x.b === m.id;
      const file = short(m.stars.find(s => s.path.toLowerCase() === x.path)?.path || (x.path === "dynamic.swz" ? "the stage list" : x.path));
      const what = x.path.endsWith(".swf") ? many(x.count, "shape") + " in " + file : x.path === "dynamic.swz" ? many(x.count, "stage") : file;
      kids.push(el("div", { className: "meet" + (x.count ? " red" : "") },
        el("p", { textContent: !x.count ? `${other.name}, in ${file}. Both fit.`
          : wins ? `${other.name}. This one shows for ${what}.` : `${other.name}. That one shows for ${what}.` }),
        x.count && !wins && el("button", { className: "quiet", textContent: "Show this one instead", onclick: guard(async () => { await api("toggle", { id: m.id, on: "1" }); await load(); }) })));
    }
  }
  kids.push(el("h3", { textContent: "What it changes" }));
  for (const part of m.parts) {
    const own = m.stars.filter(s => s.part === part);
    kids.push(el("div", { className: "part" }, el("div", { className: "phead" }, el("b", { textContent: part }), m.parts.length > 1 && partSwitch(m, part)), ...own.map(s => {
      const name = el("span", { textContent: short(s.path) }), n = el("span", { textContent: s.path.endsWith(".swf") ? many(s.n, "shape") : "" });
      return s.path.startsWith("Stage: ") ? el("div", { className: "file" }, name, n)
        : el("button", { className: "file", title: "Preview " + s.path, onclick: () => openShowcase(m, s.path) }, name, n);
    })));
  }
  kids.push(el("div", { className: "acts" },
    el("button", { className: "quiet", textContent: "Rename", onclick: () => rename(m) }),
    el("button", { className: "quiet", textContent: "Share", onclick: () => share(m) }),
    el("button", { className: "quiet", textContent: "Delete", onclick: () => m.applied
      ? say(`${m.name} is still in the game. Switch it off, apply, then delete it.`)
      : ask("Delete " + m.name + "?", "It leaves your library. You can add it again from its file or the catalogue.", "Delete", async () => { await api("remove", { id: m.id }); sel = null; await load(); }) }),
    el("button", { className: "quiet", textContent: "Close", onclick: () => choose(null) })));
  p.replaceChildren(...kids);
}

/* ---------------- the bottom edge ---------------- */

function drawFoot() {
  const n = st.changes, s = $("status");
  document.querySelector("footer").classList.toggle("lit", n > 0 && !!st.game);
  $("apply").disabled = !n || !st.game;
  $("apply").textContent = !n ? (st.applied ? "Up to date" : "Nothing to apply") : st.updated ? "Put mods back" : n === 1 ? "Apply" : `Apply ${n} changes`;
  $("sound").textContent = st.quiet ? "Sound off" : "Sound on";
  $("clean").hidden = !st.installed; $("play").hidden = !st.game;
  if (!st.game) s.replaceChildren(el("b", { textContent: "Brawlhalla was not found" }), el("button", { className: "quiet", textContent: "Choose its folder", onclick: folder }));
  else if (st.updated) s.replaceChildren(el("b", { textContent: "Brawlhalla has updated" }), "The update replaced some of your mods.");
  else s.replaceChildren(el("b", { textContent: st.applied ? many(st.applied, "mod") + " in the game" : "No mods applied" }), n ? "Changes are waiting." : st.applied ? "Only you can see them." : "");
}
function folder() {
  form("Where is Brawlhalla?", "In Steam, right-click Brawlhalla, choose Manage, then Browse local files. Copy the address of the folder that opens.",
    [["path", "Folder", st.game || ""]], "Use this folder", async v => { await api("game", v); await load(); });
}

async function load() {
  st = await api("state");
  if (sel && !mod(sel)) sel = null;
  drawFilter(); drawPanel(); drawSky(); drawFoot();
  if (view === "sets") drawSets();
  if (view === "cat") drawCat();
  makeAll();
}

/* ---------------- catalogue ---------------- */

async function show(v) {
  view = v;
  $("sky").hidden = v !== "sky"; $("sets").hidden = v !== "sets"; $("cat").hidden = v !== "cat";
  for (const [b, k] of [["tabSky", "sky"], ["tabSets", "sets"], ["tabCat", "cat"]]) v === k ? $(b).setAttribute("aria-current", "page") : $(b).removeAttribute("aria-current");
  part = "All"; drawFilter(); drawPanel(); if (v === "sky") drawSky(); if (v === "sets") drawSets();
  if (v !== "cat") return;
  if (!cat) $("cat").replaceChildren(el("div", { className: "empty" }, el("p", { textContent: "Looking for mods…" })));
  try { cat = await api("catalogue"); drawFilter(); drawCat(); }
  catch (e) {
    cat = null;
    $("cat").replaceChildren(el("div", { className: "empty" }, el("h2", { textContent: "The catalogue did not open" }), el("p", { textContent: e.message }), el("button", { className: "line", textContent: "Try again", onclick: () => show("cat") })));
  }
}
function drawCat() {
  if (!cat) return;
  if (!cat.mods.length) {
    $("cat").replaceChildren(el("div", { className: "empty" }, lone(), el("h2", { textContent: "Nothing published yet" }), el("p", { textContent: "New mods will appear here. You can still add a mod from a file." })));
    return;
  }
  $("cat").replaceChildren(el("div", { className: "list" }, ...cat.mods.filter(l => part === "All" || l.parts?.includes(part)).map(l => {
    const have = mod(l.id), old = have && have.modVersion !== l.version;
    const pic = el("div", { className: "pic" });
    const fallback = () => pic.replaceChildren(constellation(l.id, Array.from({ length: Math.max(1, l.files) }, (_, i) => ({ path: "" + i, n: 8 + i * 9 }))));
    const wear = l.colors && (l.want || (have && have.color) || l.colors[0].name), look = l.colors?.find(c => c.name === wear)?.face || l.face;
    if (look && !l.preview) pic.append(reel(look, `/api/picture?id=${l.id}&color=${encodeURIComponent(wear || "")}`, "Preview of " + l.name));
    else l.preview ? pic.append(el("img", { src: "/api/picture?id=" + l.id, alt: "Preview of " + l.name, loading: "lazy", onerror: fallback })) : fallback();
    const btn = have && !old ? el("span", { className: "have", textContent: "In your mods" })
      : el("button", { className: "line", textContent: old ? "Update" : "Get", onclick: guard(async () => { await fetchMod(l); say(`${l.name} is ready. Press Apply to put it in the game.`); }) });
    btn.setAttribute("aria-label", `${btn.textContent}: ${l.name}`);
    const card = el("article", { className: "card" }, pic, el("div", { className: "row" },
      el("div", {}, el("b", { textContent: l.name }), el("small", { textContent: [l.author && "By " + l.author, l.parts?.length ? listed(l.parts) : l.kind, size(l.size)].filter(Boolean).join(", ") })), btn),
      l.colors && el("div", { className: "wears" }, swatches(l.name, l.colors, wear, guard(async c => {
        l.want = c;
        if (have) { await api("color", { id: l.id, color: c }); await load(); } else drawCat();
        document.querySelector(`.card[data-id="${CSS.escape(l.id)}"] [aria-checked=true]`)?.focus();
      })), el("span", { textContent: wear })),
      l.note && el("p", { textContent: l.note }), l.layout && el("p", { textContent: "Changes the stage itself. Not for online play." }));
    card.dataset.id = l.id;
    return card;
  })));
}

/* Bring a mod in from the catalogue, switched on and in the color asked for. */
const fetchMod = l => working(`Getting ${l.name}…`, async () => {
  const have = mod(l.id);
  const id = have && have.modVersion === l.version ? l.id : (await api("get", { id: l.id })).id;
  await load();
  if (!mod(id).on) await api("toggle", { id, on: "1" });
  if (l.want && mod(id).colors?.some(c => c.name === l.want)) await api("color", { id, color: l.want });
  await load();
  return id;
});

/* A "Get" button on a website was pressed: show what it is and ask. */
const follow = guard(async () => {
  const { link } = await api("pending");
  if (!link) return;
  cat = cat?.mods?.length ? cat : await working("Finding that mod…", () => api("catalogue"));
  const l = cat.mods.find(x => x.id === link.id);
  if (!l) { say("That mod is not in the catalogue. It may have been taken down."); return; }
  l.want = l.colors?.find(c => c.name.toLowerCase() === link.color.toLowerCase())?.name || l.colors?.[0].name;
  const box = el("div", { className: "offer" });
  const paint = () => {
    const look = l.colors?.find(c => c.name === l.want)?.face || l.face;
    box.replaceChildren(l.preview ? el("img", { src: "/api/picture?id=" + l.id, alt: "Preview of " + l.name })
      : look ? reel(look, `/api/picture?id=${l.id}&color=${encodeURIComponent(l.want || "")}`, "Preview of " + l.name) : "",
      l.colors ? el("div", { className: "wears mid" }, swatches(l.name, l.colors, l.want, c => { l.want = c; paint(); box.querySelector("[aria-checked=true]").focus(); }), el("span", { textContent: l.want })) : "",
      el("button", { type: "button", className: "quiet", textContent: "Only add it to my mods", onclick: guard(async () => { $("dlg").close(); await fetchMod(l); show("sky"); say(`${l.name} is ready. Press Apply to put it in the game.`); }) }));
  };
  paint();
  form(`Get ${l.name}?`, [l.author && "By " + l.author, l.parts?.length ? listed(l.parts) : l.kind, size(l.size)].filter(Boolean).join(", ") + ". You came here from a website link." + (l.layout ? " This one changes the stage itself, so it is not for online play." : ""),
    [], "Put it in the game", async () => { setTimeout(guard(async () => { await fetchMod(l); show("sky"); chime(); apply(false)(); }), 0); }, box);
});

/* ---------------- adding ---------------- */

const bring = guard(async files => {
  files = files.filter(f => !/(^|\/)(desktop\.ini|\.DS_Store|Thumbs\.db)$/i.test(f.path));
  if (!files.length) return;
  let ids = [];
  await working(files.length > 1 ? "Reading your mods…" : "Reading the mod…", async () => {
    const d = new FormData();
    for (const f of files) { d.append("path", f.path); d.append("file", f.file); }
    const r = await api("import", d, true);
    ids = [...new Set(r.ids)];
    await load();
    let off = 0;
    for (const id of ids) if (!mod(id).on) {
      await api("toggle", { id, on: "1" });
      if (ids.length < 2) continue;
      // several at once: leave off any that would cover one already on
      st = await api("state");
      if (st.meets.some(x => x.b === id && x.count)) { await api("toggle", { id, on: "0" }); off++; }
    }
    sel = ids.length === 1 ? ids[0] : null;
    if (view !== "sky") show("sky"); else { part = "All"; }
    await load();
    document.querySelector(`.mod[data-id="${CSS.escape(ids[0])}"]`)?.scrollIntoView({ block: "center" });
    say([ids.length > 1 && `Added ${ids.length} mods.` + (off ? ` ${off} ${off === 1 ? "is" : "are"} switched off, because ${off === 1 ? "it changes" : "they change"} the same things as another one.` : ""), ...(r.notes || [])]);
  });
  const no = ids.filter(i => mod(i)?.unnamed);
  if (no.length) rename(mod(no[0]), no.slice(1));
});
async function walk(entry, at = "") {
  if (entry.isFile) return [{ path: at + entry.name, file: await new Promise((y, n) => entry.file(y, n)) }];
  const rd = entry.createReader(), out = [];
  for (;;) {
    const l = await new Promise((y, n) => rd.readEntries(y, n));
    if (!l.length) return out;
    for (const e of l) out.push(...await walk(e, at + entry.name + "/"));
  }
}
let depth = 0;
const carries = e => [...(e.dataTransfer?.types || [])].includes("Files");
addEventListener("dragenter", e => { if (carries(e)) { depth++; $("drop").hidden = false; } });
addEventListener("dragleave", e => { if (carries(e) && --depth <= 0) { depth = 0; $("drop").hidden = true; } });
addEventListener("dragover", e => e.preventDefault());
addEventListener("drop", guard(async e => {
  e.preventDefault(); depth = 0; $("drop").hidden = true;
  const es = [...e.dataTransfer.items].map(i => i.webkitGetAsEntry?.()).filter(Boolean);
  const out = [];
  for (const x of es) out.push(...await walk(x));
  await bring(out);
}));
$("add").onclick = () => $("pick").click();
$("pick").onchange = e => { bring([...e.target.files].map(f => ({ path: f.name, file: f }))); e.target.value = ""; };

/* ---------------- dialogs ---------------- */

function form(title, text, fields, yes, act, extra) {
  const d = $("dlg"), err = el("p", { className: "err" });
  err.setAttribute("role", "alert");
  const ins = fields.map(([k, label, v, big, max]) => { const i = el(big ? "textarea" : "input", { name: k, value: v }); if (max) i.maxLength = max; return el("label", { textContent: label }, i); });
  const f = el("form", { onsubmit: async e => {
    e.preventDefault();
    try { await act(Object.fromEntries(new FormData(f))); d.close(); } catch (x) { err.textContent = x.message; }
  } }, el("h2", { textContent: title }), el("p", { textContent: text }), ...ins, extra, err,
    el("div", { className: "btns" }, el("button", { type: "button", className: "quiet", textContent: "Cancel", onclick: () => d.close() }), el("button", { className: "go", textContent: yes })));
  if (d.open) d.close();
  d.replaceChildren(f); d.showModal();
}
const ask = (t, x, yes, act) => form(t, x, [], yes, act);
/* Naming one mod, or several that came in without a name, one after another. */
function rename(m, rest = []) {
  const kind = m.parts.length === 1 ? m.parts[0].toLowerCase() : "mod";
  const pic = m.faces?.length ? el("div", { className: "who" }, clipOf(m, 0)) : "";
  form(m.unnamed ? "What is this mod called?" : "Rename " + m.name, m.unnamed ? `${kind === "mod" ? "It" : m.parts[0] + ". It"} came without a name. Put one in brackets, like SFX_1 (The Spot).swf, and it is picked up by itself.` : "This changes its name in your loader.",
    [["name", "Name", m.unnamed ? "" : m.name, 0, 48]], "Save name", async v => {
      const r = await api("rename", { id: m.id, name: v.name });
      if (sel === m.id) sel = r.id;
      await load();
      const next = rest.map(mod).find(x => x?.unnamed);
      if (next) setTimeout(() => rename(next, rest.filter(i => i !== next.id)), 0);
    }, pic);
  $("dlg").querySelector("input").required = true;
}

function share(m) {
  const file = el("input", { type: "file", accept: ".png,.jpg,.jpeg,.gif" });
  form("Share " + m.name, "This makes one .kmod file to send to people, and adds it to the catalogue folder on this computer. How it was made in KIS is never included.",
    [["name", "Name", m.name, 0, 48], ["author", "Made by", m.author || localStorage.author || "", 0, 40], ["version", "Version", m.modVersion || "1.0", 0, 16], ["note", "About it", m.note, 1, 400]],
    "Make the file", async v => {
      if (!mod(m.id).faced) { try { await makeFaces(m); } catch (e) { console.warn(e); } }
      if (file.files[0]) await api(`setpreview?id=${m.id}&name=${encodeURIComponent(file.files[0].name)}`, file.files[0], true);
      const r = await api("share", { ...v, id: m.id });
      try { localStorage.author = v.author; } catch (e) { }
      await load(); say("Saved to " + r.path);
    }, el("label", { textContent: m.preview ? "Change the preview picture" : "Preview picture" }, el("br"), file));
}

/* ---------------- buttons ---------------- */

const apply = clean => guard(() => working(clean ? "Putting the game's own files back…" : "Putting your mods in the game…", async () => {
  let r;
  const back = st.updated && !clean;
  try { r = await api("apply", clean ? { clean: "1" } : {}); } finally { await load(); }
  say([...r.failed, ...r.notes, back && st.canWatch && !st.watch && "Your mods are back in. The loader can offer this by itself after every Brawlhalla update, even while it is closed: turn that on in Settings."]);
}));
/* The sound that goes with Apply. */
const wow = new Audio("apply.mp3");
wow.preload = "auto"; wow.volume = .7;
const chime = () => { if (!st.quiet) { wow.currentTime = 0; wow.play().catch(() => { }); } };
$("apply").onclick = () => { chime(); apply(false)(); };
$("sound").onclick = guard(async () => { if (!st.quiet) wow.pause(); await api("quiet", { on: st.quiet ? "0" : "1" }); await load(); });
$("clean").onclick = () => ask("Take all mods out?", "Every file goes back to how it was before the loader changed it. Your mods stay here, so you can apply them again later.", "Take them out", () => { apply(true)(); });
/* An update may have come since the loader was opened: look before starting. */
const start = () => api("play", {});
$("play").onclick = guard(async () => {
  await load();
  if (!st.updated) return start();
  form("Brawlhalla has updated", "The update took some of your mods out. Put them back before you play?", [], "Put them back and play", async () => {
    const r = await working("Putting your mods back…", () => api("restore", {}));
    await load(); say([...r.failed, ...r.notes]); await start();
  }, el("button", { type: "button", className: "quiet", textContent: "Play without them", onclick: guard(async () => { $("dlg").close(); await start(); }) }));
});
$("tabSky").onclick = () => show("sky");
$("tabSets").onclick = () => show("sets");
$("prefs").onclick = prefs;
$("tabCat").onclick = () => show("cat");
addEventListener("keydown", e => { if (e.key === "Escape" && !$("dlg").open && sel) choose(null); });
addEventListener("focus", guard(load));

/* ---------------- space ---------------- */

const calm = matchMedia("(prefers-reduced-motion:reduce)").matches;
function space() {
  const c = $("space"), g = c.getContext("2d"), q = Math.min(2, devicePixelRatio || 1);
  const W = c.width = innerWidth * q, H = c.height = innerHeight * q, r = rng("kimi");
  const dust = Array.from({ length: Math.round(innerWidth * innerHeight / 4200) }, () => ({ x: r() * W, y: r() * H, s: (.35 + r() ** 5 * .9) * q, a: .25 + r() * .55, p: r() * 6.28, red: r() < .035 }));
  clearInterval(space.t);
  const draw = t => {
    g.clearRect(0, 0, W, H);
    for (const d of dust) {
      g.globalAlpha = d.a * (calm ? 1 : .7 + .3 * Math.sin(t / 1900 + d.p));
      g.fillStyle = d.red ? "#ff2e3e" : "#fff";
      g.beginPath(); g.arc(d.x, d.y, d.s, 0, 6.3); g.fill();
    }
  };
  draw(0);
  if (!calm) space.t = setInterval(() => { if (!document.hidden) draw(performance.now()); }, 120);
}
addEventListener("resize", () => { space(); links(); });
space();
new EventSource("/api/live").onmessage = guard(async () => { await load(); await follow(); });
guard(load)().then(() => { follow(); lookForUpdate(); return document.fonts.ready; }).then(links);
setInterval(lookForUpdate, 6 * 3600e3);
