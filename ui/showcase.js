"use strict";
/* The showcase: every animation a mod changes, file by file, beside the
   original. It plays the art itself, the way KIS's own showcase does. */

const SHOW = { m: null, file: null, view: "mod", how: "all", speed: 1, clips: [], at: 0, run: 0, t: 0 };

/* What a mod has to show, one entry per game file, stages by their folder. */
function filesOf(m) {
  const out = m.stars.filter(s => /\.swf$/i.test(s.path)).map(s => ({ part: s.part, name: short(s.path), path: s.path }));
  const dirs = new Map();
  for (const s of m.stars) if (/\.(png|jpe?g)$/i.test(s.path)) {
    const seg = s.path.split("/");
    let d = seg.length > 2 ? seg[1] : "Pictures";
    if (/^backgrounds$/i.test(d)) d = seg.at(-1).replace(/^BG_|\.\w+$/gi, "");
    const k = d.toLowerCase();
    if (!dirs.has(k)) dirs.set(k, { part: s.part, name: nameOf(d), pics: [] });
    dirs.get(k).pics.push(s.path);
  }
  out.push(...dirs.values());
  return out.sort((a, b) => st.partOrder.indexOf(a.part) - st.partOrder.indexOf(b.part) || a.name.localeCompare(b.name));
}

/* The game's name for an animation, less the words its whole file shares. */
function clipName(raw, part) {
  let s = nameOf(raw.replace(/^a_nojump/i, "a_").replace(/_(Gold)?Skyforged?$/, (m, g) => g ? "_Gold" : ""));
  if (part === "Weapons") s = s.replace(/^Weapon (?=.)/, "");
  if (part === "Hit animations") s = s.replace(/^Hit: ?(React )?/, "").replace(/^Hit React (?=.)/, "Hit ").replace(/^Attack Special (.+?) ?Hit React/, "$1");
  return s.charAt(0).toUpperCase() + s.slice(1);
}

async function openShowcase(m, path) {
  const files = filesOf(m), S = SHOW, box = $("show");
  S.m = m; S.files = files;
  const f = files.find(x => x.path === path || x.pics?.includes(path)) || files.find(x => x.part === S.file?.part && x.name === S.file?.name) || files[0];
  const seg = (label, key, opts) => {
    const g = el("div", { className: "seg" });
    g.setAttribute("role", "group"); g.setAttribute("aria-label", label);
    for (const [v, t] of opts) {
      const b = el("button", { textContent: t, onclick: () => { S[key] = v; S.t = 0; S.dirty = true; [...g.children].forEach(c => c.setAttribute("aria-pressed", c === b)); marks(); } });
      b.setAttribute("aria-pressed", S[key] === v); g.append(b);
    }
    return g;
  };
  const list = el("nav", { className: "files" });
  list.setAttribute("aria-label", "Files in this mod");
  for (const x of files) {
    const b = el("button", { onclick: () => openFile(x) }, el("b", { textContent: x.part }), el("small", { textContent: x.name }));
    x.button = b; list.append(b);
  }
  if (m.stars.some(s => s.path.startsWith("Stage: "))) list.append(el("p", { textContent: "This mod also edits stage layouts, which can only be seen in game." }));
  S.canvas = el("canvas", { onclick: hitCell });
  S.canvas.setAttribute("role", "img");
  S.msg = el("p", { className: "msg" }); S.names = el("div", { className: "names" });
  S.use = el("button", { className: "quiet", textContent: "Use as its face", onclick: guard(useFace) });
  box.replaceChildren(
    el("div", { className: "head" }, el("h2", { textContent: m.name }), m.colors ? swatches(m.name, m.colors, m.color, async c => { await paint1(m, c); openShowcase(mod(m.id)); }) : "",
      el("button", { className: "line", textContent: "Close", onclick: () => box.close() })),
    el("div", { className: "bar" }, seg("Show", "view", [["mod", "Mod"], ["original", "Original"], ["both", "Side by side"]]),
      seg("Arrange", "how", [["one", "One"], ["all", "All at once"], ["turn", "One after another"]]), seg("Speed", "speed", [[1, "Game speed"], [.5, "Half speed"]])),
    list, el("div", { className: "screen" }, S.canvas, S.msg), el("div", { className: "foot" }, S.names, S.use));
  box.onclose = () => { S.run++; S.clips = []; S.m = null; box.replaceChildren(); };
  box.onkeydown = e => {
    if (!/^Arrow(Left|Right)$/.test(e.key) || e.target.getAttribute("role") === "radio" || !S.clips.length) return;
    e.preventDefault(); pickClip((S.at + (e.key === "ArrowRight" ? 1 : -1) + S.clips.length) % S.clips.length);
  };
  if (!box.open) box.showModal();
  if (f) await openFile(f); else S.msg.textContent = "There is nothing to preview in this mod.";
}

/* Clips appear one by one as they are drawn, so a big file starts at once. */
async function openFile(f) {
  const S = SHOW, run = ++S.run, m = S.m;
  S.file = f; S.clips = []; S.at = 0; S.t = 0; S.dirty = true; S.done = false;
  for (const x of S.files) x === f ? x.button.setAttribute("aria-current", "true") : x.button.removeAttribute("aria-current");
  S.names.replaceChildren(); S.msg.textContent = "Drawing…"; marks();
  const color = encodeURIComponent(m.color || "");
  try {
    if (f.pics) {
      for (const p of f.pics) {
        const q = encodeURIComponent(p);
        const [a, b] = await Promise.all([picture(`/api/file?id=${m.id}&color=${color}&path=${q}`).catch(() => null), picture("/api/original?path=" + q).catch(() => null)]);
        if (run !== S.run) return;
        if (a) addClip({ name: short(p).replace(/\.\w+$/, ""), L: 1, a, b, box: { x: 0, y: 0, w: a.width, h: a.height } });
      }
    } else {
      const q = encodeURIComponent(f.path);
      const [r1, r2] = await Promise.all([fetch(`/api/art?id=${m.id}&color=${color}&path=${q}`), fetch("/api/original?path=" + q)]);
      if (!r1.ok || !r2.ok) throw new Error((await (r1.ok ? r2 : r1).json()).error);
      const changed = new Set(JSON.parse(r1.headers.get("X-Changed")));
      const A = await openArt(await r1.arrayBuffer()), B = await openArt(await r2.arrayBuffer());
      A.cache = new Map(); B.cache = new Map();
      const all = A.anims.filter(a => a.name && a.shapes.filter(s => changed.has(s)).length > a.shapes.length * .5)
        .map(a => ({ a, L: playLength(A, a.id) })).sort((x, y) => (y.L > 1) - (x.L > 1) || x.a.name.localeCompare(y.a.name, "en", { numeric: true }));
      const seen = new Map();
      for (const { a } of all) { const n = clipName(a.name, f.part); seen.set(n, (seen.get(n) || 0) + 1); }
      const no = new Map();
      for (const { a, L } of all) {
        await rasters(A, a.shapes, A.cache); await rasters(B, a.shapes, B.cache);
        const box = measure(A, a.id, [...Array(L).keys()], A.cache);
        if (run !== S.run) return;
        if (!box) continue;
        const n = clipName(a.name, f.part); no.set(n, (no.get(n) || 0) + 1);
        addClip({ name: seen.get(n) > 1 ? `${n} ${no.get(n)}` : n, id: a.id, L, A, B, box, peak: box.inks.indexOf(box.ink), shapes: a.shapes });
        await pause();
      }
    }
    S.done = true;
    S.msg.textContent = S.clips.length ? "" : "There is nothing to preview in this file.";
  } catch (e) { if (run === S.run) S.msg.textContent = e.message; }
}
function addClip(c) {
  const S = SHOW, i = S.clips.push(c) - 1;
  c.button = el("button", { textContent: c.name, onclick: () => pickClip(i) });
  S.names.append(c.button); S.msg.textContent = ""; S.dirty = true; marks();
}
function pickClip(i) {
  const S = SHOW; S.at = i; S.t = 0; S.dirty = true;
  if (S.how === "all") { S.how = "one"; [...document.querySelectorAll('#show [aria-label=Arrange] button')].forEach((b, k) => b.setAttribute("aria-pressed", k === 0)); }
  marks();
}
function marks() {
  const S = SHOW, one = S.how !== "all";
  S.clips.forEach((c, i) => c.button.setAttribute("aria-pressed", one && i === S.at));
  if (one) { const b = S.clips[S.at]?.button, n = S.names; if (b) n.scrollLeft = b.offsetLeft - n.clientWidth / 2 + b.offsetWidth / 2; }
  S.use.hidden = !one || !S.clips.length;
  S.canvas.setAttribute("aria-label", one && S.clips[S.at] ? S.clips[S.at].name : `${S.clips.length} animations from ${S.file?.name}`);
}

/* ---------------- drawing ---------------- */

/* The grid that gives every clip the most room. */
function gridOf(n, W, H, wide) {
  let best = [1, 1, 0];
  for (let c = 1; c <= n; c++) { const r = Math.ceil(n / c), w = W / c, h = H / r - 20, s = Math.min(w / wide, h); if (s > best[2]) best = [c, r, s]; }
  return best;
}
function cells(W, H) {
  const S = SHOW, both = S.view === "both" ? 2 : 1;
  if (S.how !== "all") return S.clips[S.at] ? [[S.clips[S.at], 0, 0, W, H]] : [];
  const [c, r] = gridOf(S.clips.length, W, H, 1.25 * both), w = W / c, h = H / r;
  return S.clips.map((k, i) => [k, i % c * w, Math.floor(i / c) * h, w, h]);
}
function drawShow() {
  const S = SHOW, cv = S.canvas, q = Math.min(2, devicePixelRatio || 1), W = cv.clientWidth, H = cv.clientHeight;
  if (!W || !H) return;
  if (cv.width !== Math.round(W * q) || cv.height !== Math.round(H * q)) { cv.width = Math.round(W * q); cv.height = Math.round(H * q); S.dirty = true; }
  const list = cells(W, H), tick = Math.floor(S.t * 24);
  if (tick === S.tick && !S.dirty) return;
  if (!S.dirty && list.every(([c]) => c.L < 2)) return;
  S.tick = tick; S.dirty = false;
  const g = cv.getContext("2d");
  g.setTransform(1, 0, 0, 1, 0, 0); g.clearRect(0, 0, cv.width, cv.height);
  const big = S.how !== "all";
  for (const [c, x, y, w, h] of list) {
    const sides = S.view === "both" ? ["original", "mod"] : [S.view], sw = w / sides.length, top = big && sides.length > 1 ? 30 : 0, foot = big ? 40 : 20, p = big ? 24 : 6;
    const T = c.L > 1 ? tick % (c.L + 6) : 0;                 // a short breath between plays
    sides.forEach((s, i) => {
      const X = (x + i * sw + p) * q, Y = (y + p + top) * q, iw = (sw - 2 * p) * q, ih = (h - 2 * p - top - foot + (big ? 0 : 6)) * q;
      if (iw < 4 || ih < 4) return;
      if (c.a) {
        const im = s === "mod" ? c.a : c.b;
        if (im) { const k = Math.min(iw / im.width, ih / im.height); g.setTransform(1, 0, 0, 1, 0, 0); g.drawImage(im, X + (iw - im.width * k) / 2, Y + (ih - im.height * k) / 2, im.width * k, im.height * k); }
      } else if (T < c.L) { const D = s === "mod" ? c.A : c.B; paint(g, D, c.id, T, fit(c.box, X, Y, iw, ih, (big ? .28 : .16) * q), D.cache); }
    });
    g.setTransform(q, 0, 0, q, 0, 0);
    g.textAlign = "center"; g.textBaseline = "middle";
    if (top) { g.font = '500 14px Plex'; g.fillStyle = "#b9b9be"; g.fillText("Original", x + w * .25, y + 20); g.fillStyle = "#fff"; g.fillText("Mod", x + w * .75, y + 20); g.fillStyle = "#3a3a40"; g.fillRect(x + w / 2, y + 16, 1, h - 70); }
    let t = c.name; g.font = big ? "500 20px Jura" : "400 12px Plex"; g.fillStyle = big ? "#fff" : "#a9a9b0";
    if (!big && w < 44) continue;
    if (g.measureText(t).width > w - 8) {
      let n = t.length - 1;
      while (n > 1 && g.measureText(t.slice(0, n).trimEnd() + "…").width > w - 8) n--;
      t = t.slice(0, n).trimEnd() + "…";
    }
    g.fillText(t, x + w / 2, y + h - (big ? 22 : 12));
  }
}
function hitCell(e) {
  const S = SHOW; if (S.how !== "all") return;
  const i = cells(S.canvas.clientWidth, S.canvas.clientHeight).findIndex(([, x, y, w, h]) => e.offsetX >= x && e.offsetX < x + w && e.offsetY >= y && e.offsetY < y + h);
  if (i >= 0) pickClip(i);
}
let showWas = 0;
(function step(now = 0) {
  requestAnimationFrame(step);
  const S = SHOW, dt = Math.min(.1, (now - showWas) / 1000); showWas = now;
  if (!S.m || !S.clips.length) return;
  if (calmly.matches && S.how === "all") { const p = S.clips.map(c => c.L); if (!S.dirty) return; }
  S.t += dt * S.speed;
  if (S.how === "turn") {
    const c = S.clips[S.at], len = c.L > 1 ? (c.L + 6) / 24 * (c.L < 12 ? 2 : 1) : .9;
    if (S.t >= len && (S.at < S.clips.length - 1 || S.done)) { S.at = (S.at + 1) % S.clips.length; S.t = 0; S.dirty = true; marks(); }
  }
  drawShow();
})();

/* Make the clip on screen the one the mod is known by. */
async function useFace() {
  const S = SHOW, m = S.m, c = S.clips[S.at];
  const step = Math.max(1, Math.ceil(c.L / FMAX)), fr = []; for (let T = 0; T < c.L; T += step) fr.push(T);
  const cols = Math.min(8, fr.length), cv = canvas(cols * FW, Math.ceil(fr.length / cols) * FH), g = cv.getContext("2d"), one = canvas(FW, FH), h = one.getContext("2d");
  fr.forEach((T, i) => {
    h.setTransform(1, 0, 0, 1, 0, 0); h.clearRect(0, 0, FW, FH);
    if (c.a) { const k = Math.min(FW / c.a.width, FH / c.a.height); h.drawImage(c.a, (FW - c.a.width * k) / 2, (FH - c.a.height * k) / 2, c.a.width * k, c.a.height * k); }
    else paint(h, c.A, c.id, T, fit(c.box, 14, 14, FW - 28, FH - 28, .16), c.A.cache);
    g.drawImage(one, i % cols * FW, Math.floor(i / cols) * FH);
  });
  const d = new FormData();
  d.append("id", m.id); d.append("color", m.color || "");
  d.append("face", JSON.stringify({ name: c.name, w: FW, h: FH, n: fr.length, cols, fps: 24 / step, rest: Math.min(fr.length - 1, Math.round((c.peak || 0) / step)), file: "" }));
  d.append("pic", await webp(cv), "f.webp");
  await api("addface", d, true); await load();
  S.use.textContent = "Done, that is its face"; setTimeout(() => { S.use.textContent = "Use as its face"; }, 1800);
}
