"use strict";
/* Making a mod's faces out of its own art, and playing them. */

const FW = 480, FH = 300, FMAX = 32;

function nameOf(s) {
  s = s.replace(/^a_+|^IW|^_+/, "").replace(/FX(Cloud)?\d*(?=_|$)|SFX|_IW$/g, "").replace(/^(S|SC|A)?FX/, "").replace(/_?Swap_?/g, " ").replace(/_/g, " ")
    .replace(/([a-z])([A-Z0-9])/g, "$1 $2").replace(/([0-9])([A-Z][a-z])/g, "$1 $2").replace(/\s+/g, " ").trim().replace(/ (on character|\d+)$/i, "").replace(/^Hit React(?= .)/, "Hit:");
  return (s || "Art").slice(0, 48);
}
async function rasters(D, ids, cache) {
  for (const id of ids) if (!cache.has(id)) {
    try { const r = await renderShape(D, id, 2), b = parseShape(D, id).bounds; cache.set(id, { cv: r.cv, m: [1 / r.sc, 0, 0, 1 / r.sc, b[0], b[2]] }); }
    catch (e) { cache.set(id, null); }
  }
}
function paint(g, D, id, T, view, cache) {
  walkSprite(D, id, T, view, null, (sid, M, cx) => {
    const r = cache.get(sid); if (!r) return;
    g.setTransform(M.multiply(new DOMMatrix(r.m)));
    g.drawImage(cx ? tinted(r.cv, cx) : r.cv, 0, 0);
  });
  g.setTransform(1, 0, 0, 1, 0, 0);
}
/* Where the art really is. Shapes often carry a wide empty margin, so it is
   drawn small once and measured. */
function measure(D, id, frames, cache) {
  let b = [1e9, 1e9, -1e9, -1e9];
  for (const T of frames) walkSprite(D, id, T, new DOMMatrix(), null, (sid, M) => {
    if (!cache.get(sid)) return;
    const s = parseShape(D, sid).bounds;
    for (const x of [s[0], s[1]]) for (const y of [s[2], s[3]]) { const p = M.transformPoint({ x, y }); b = [Math.min(b[0], p.x), Math.min(b[1], p.y), Math.max(b[2], p.x), Math.max(b[3], p.y)]; }
  });
  if (!(b[2] > b[0] && b[3] > b[1])) return null;
  const k = 200 / Math.max(b[2] - b[0], b[3] - b[1]), w = Math.max(1, Math.ceil((b[2] - b[0]) * k)), h = Math.max(1, Math.ceil((b[3] - b[1]) * k));
  const c = canvas(w, h), g = c.getContext("2d", { willReadFrequently: true });
  let x0 = w, y0 = h, x1 = -1, y1 = -1;
  const inks = frames.map(T => {
    g.clearRect(0, 0, w, h);
    paint(g, D, id, T, new DOMMatrix([k, 0, 0, k, -b[0] * k, -b[1] * k]), cache);
    const d = g.getImageData(0, 0, w, h).data;
    let ink = 0;
    for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) { const a = d[(y * w + x) * 4 + 3]; if (a > 24) { ink += a / 255; x0 = Math.min(x0, x); x1 = Math.max(x1, x); y0 = Math.min(y0, y); y1 = Math.max(y1, y); } }
    return ink / k / k;
  });
  if (x1 < 0) return null;
  return { x: b[0] + x0 / k, y: b[1] + y0 / k, w: (x1 - x0 + 1) / k, h: (y1 - y0 + 1) / k, ink: Math.max(...inks), inks };
}
const fit = (b, X, Y, W, H, most = 1e9) => {
  const k = Math.min(W / b.w, H / b.h, most);
  return new DOMMatrix([k, 0, 0, k, X + W / 2 - (b.x + b.w / 2) * k, Y + H / 2 - (b.y + b.h / 2) * k]);
};
const webp = c => new Promise(y => c.toBlob(y, "image/webp", .84));
const pause = () => new Promise(r => setTimeout(r, 0));

/* The animation each kind of mod is known by, so that all dash mods show the
   same move and only the art differs. */
const KNOWN_BY = { "sfx_1.swf": "a_WallSlipJumpDustFX3", "bones_ahsoka.swf": "a_DodgeFX", "sfx_hitreacts.swf": "a_HitReactExplosion01" };

async function facesOfSwf(m, path) {
  const star = KNOWN_BY[path.split("/").pop().toLowerCase()];
  const res = await fetch(`/api/art?id=${m.id}&color=${encodeURIComponent(m.color || "")}&path=${encodeURIComponent(path)}`);
  if (!res.ok) return [];
  const changed = new Set(JSON.parse(res.headers.get("X-Changed"))), D = await openArt(await res.arrayBuffer());
  const cache = new Map(), all = [];
  for (const a of D.anims) {
    const mine = a.shapes.filter(s => changed.has(s));
    if (a.name && mine.length) all.push({ ...a, mine, L: playLength(D, a.id), part: mine.length / a.shapes.length });
  }
  const out = [], used = new Set(), stems = new Set();
  const moving = all.filter(a => a.L > 4 && a.part > .4)
    .map(a => ({ ...a, score: a.part * Math.log2(2 + a.mine.length) * Math.min(1.6, .7 + a.L / 24) * (/dash|jump|dodge|swoosh|hitreact|KO|attack/i.test(a.name) ? 1.35 : 1) }))
    .sort((a, b) => (b.name === star) - (a.name === star) || b.score - a.score);
  let tried = 0;
  for (const a of moving) {
    if (out.length >= 5 || tried > 24) break;
    const stem = nameOf(a.name.replace(/_?Swap.*$/, ""));
    if (stems.has(stem) || a.mine.filter(s => used.has(s)).length > a.mine.length * .4) continue;
    tried++;
    const step = Math.max(1, Math.ceil(a.L / FMAX));
    let frames = [];
    for (let T = 0; T < a.L; T += step) frames.push(T);
    await rasters(D, a.shapes, cache); await pause();
    const b = measure(D, a.id, frames, cache);
    if (!b || Math.max(b.w, b.h) < 700) continue;       // too small to be anything worth looking at
    // leave out the empty moments at either end
    const live = b.inks.map(x => x > b.ink * .06), from = live.indexOf(true), to = live.lastIndexOf(true) + 1;
    if (to - from < 3) continue;
    frames = frames.slice(from, to);
    const cols = Math.min(8, frames.length), strip = canvas(cols * FW, Math.ceil(frames.length / cols) * FH), g = strip.getContext("2d");
    const one = canvas(FW, FH), h = one.getContext("2d"), view = fit(b, 14, 14, FW - 28, FH - 28, .16);
    const full = Math.min(1, b.ink * view.a ** 2 / (FW * FH) * 3.2);   // how much of the picture it fills at its peak
    frames.forEach((T, i) => { h.clearRect(0, 0, FW, FH); paint(h, D, a.id, T, view, cache); g.drawImage(one, i % cols * FW, Math.floor(i / cols) * FH); });
    out.push({ score: a.name === star ? 8 : Math.min(7.9, a.score * (.25 + full) + 1), rest: b.inks.indexOf(b.ink) - from, name: nameOf(a.name), w: FW, h: FH, n: frames.length, cols, fps: 24 / step, cv: strip });
    a.mine.forEach(s => used.add(s)); stems.add(stem);
    await pause();
  }
  /* Weapons and costumes do not move by themselves: line the best ones up. */
  const still = all.filter(a => a.L <= 4 && a.part > .4);
  if (still.length > 2 || (still.length && !out.length)) {
    const kinds = new Map();
    for (const a of still) {
      await rasters(D, a.shapes, cache);
      const b = measure(D, a.id, [0], cache);
      if (!b || Math.max(b.w, b.h) < 300) continue;
      const kind = (a.name.match(/^a_(?:Weapon)?([A-Z][a-z]+)/) || [0, a.name])[1], was = kinds.get(kind);
      if (!was || b.ink > was.b.ink) kinds.set(kind, { a, b, kind });
    }
    const best = [...kinds.values()].sort((x, y) => y.b.ink - x.b.ink).slice(0, 8);
    if (best.length && (best.length > 2 || !out.length)) {
      const cv = canvas(FW, FH), g = cv.getContext("2d");
      const rows = best.length > 4 ? 2 : 1, per = Math.ceil(best.length / rows);
      best.forEach((x, i) => {
        const r = Math.floor(i / per), n = r === rows - 1 ? best.length - per * (rows - 1) : per, w = (FW - 24) / n, hh = (FH - 24) / rows;
        paint(g, D, x.a.id, 0, fit(x.b, 12 + (i % per) * w + 7, 12 + r * hh + 7, w - 14, hh - 14, .2), cache);
      });
      out.push({ score: best.length > 4 ? 9 : 2, name: best.length === 1 ? nameOf(best[0].a.name) : "Weapons and parts", w: FW, h: FH, n: 1, cols: 1, fps: 1, cv });
    }
  }
  return out;
}
const picture = src => new Promise((y, n) => { const i = new Image(); i.onload = () => y(i); i.onerror = n; i.src = src; });

/* A stage: its background, with the biggest platform standing in it. */
async function facesOfPictures(m) {
  const get = p => picture(`/api/file?id=${m.id}&color=${encodeURIComponent(m.color || "")}&path=${encodeURIComponent(p)}`).catch(() => null), out = [];
  const art = m.files.filter(f => /^mapart\//i.test(f)), backs = art.filter(f => /\/backgrounds\//i.test(f)), dirs = new Map();
  for (const f of art) if (!backs.includes(f)) { const d = f.split("/")[1]; dirs.set(d, [...(dirs.get(d) || []), f]); }
  const scene = async (back, list, name) => {
    const cv = canvas(FW, FH), g = cv.getContext("2d"), b = back && await get(back);
    if (b) { const k = Math.max(FW / b.width, FH / b.height); g.drawImage(b, (FW - b.width * k) / 2, (FH - b.height * k) / 2, b.width * k, b.height * k); }
    let big = null;
    for (const p of list) { const i = await get(p); if (i && (!big || i.width * i.height > big.width * big.height)) big = i; }
    if (big) { const k = Math.min(FW * (b ? .7 : .94) / big.width, FH * (b ? .62 : .9) / big.height); g.drawImage(big, (FW - big.width * k) / 2, b ? FH * .93 - big.height * k : (FH - big.height * k) / 2, big.width * k, big.height * k); }
    if (b || big) out.push({ score: b ? 4 : 3, name, w: FW, h: FH, n: 1, cols: 1, fps: 1, cv });
  };
  const left = new Set(backs);
  for (const [d, l] of dirs) {
    const b = backs.find(x => x.toLowerCase().includes("bg_" + d.toLowerCase()));
    left.delete(b); await scene(b, l, nameOf(d));
  }
  for (const b of left) await scene(b, [], nameOf(b.split("/").pop().replace(/^BG_|\.\w+$/gi, "")));
  if (!art.length && m.files.length) await scene(null, m.files, "Picture");
  return out;
}

/* The color a face mostly is, for the swatch of a color whose name says nothing. */
function mainColor(cv) {
  const d = cv.getContext("2d").getImageData(0, 0, cv.width, cv.height).data, n = new Map();
  for (let i = 0; i < d.length; i += 16) if (d[i + 3] > 200) { const k = d[i] >> 4 << 8 | d[i + 1] >> 4 << 4 | d[i + 2] >> 4; n.set(k, (n.get(k) || 0) + 1); }
  const k = [...n].sort((a, b) => b[1] - a[1])[0]?.[0];
  return k === undefined ? "" : "#" + [k >> 8, k >> 4 & 15, k & 15].map(v => (v * 17).toString(16).padStart(2, "0")).join("");
}

async function makeFaces(m) {
  // a mod in several colors: each gets its own, fewer, since there are many
  if (m.colors?.length && !m.one) {
    for (const c of m.colors) if (!c.faced) await makeFaces({ ...m, ...c, id: m.id, color: c.name, one: true, most: m.colors.length > 4 ? 3 : 6 });
    return;
  }
  const most = m.most || 8;
  const sets = [];
  for (const p of m.patches) { try { const part = m.stars?.find(s => s.path === p.path)?.part; sets.push((await facesOfSwf(m, p.path)).map(f => ({ ...f, part }))); } catch (e) { console.warn(p.path, e); } }
  try { const f = await facesOfPictures(m); if (f.length) sets.push(f.map(x => ({ ...x, part: "Maps" }))); } catch (e) { console.warn(e); }
  sets.forEach(s => s.sort((a, b) => b.score - a.score));
  sets.sort((a, b) => (b[0]?.score || 0) - (a[0]?.score || 0));
  const pick = [];                                        // the best of each file, then the seconds
  for (let i = 0; pick.length < most && sets.some(s => s[i]); i++) for (const s of sets) if (s[i] && pick.length < most) pick.push(s[i]);
  const d = new FormData(), meta = [];
  d.append("id", m.id);
  if (m.one) { d.append("color", m.color); d.append("hex", pick[0] ? mainColor(pick[0].cv) : ""); }
  for (const { cv, score, ...f } of pick) { const b = await webp(cv); if (b && b.type === "image/webp" && b.size < 4e6) { meta.push({ ...f, file: "" }); d.append("pic", b, "f.webp"); } }
  d.append("faces", JSON.stringify(meta));
  await api("setfaces", d, true);
}

/* ---------------- playing ---------------- */

const reels = new Set();
const calmly = matchMedia("(prefers-reduced-motion:reduce)");
/* A canvas showing one face. `when` says whether it should be moving now. */
function reel(f, src, alt, when = () => true, wait = .45) {
  const c = canvas(f.w, f.h);
  c.className = "reel"; c.setAttribute("role", "img"); c.setAttribute("aria-label", alt);
  const r = { c, f, img: new Image(), at: -1, when, wait, t: 0 };
  r.rest = Math.min(f.n - 1, f.rest || 0);               // the moment it is at its fullest
  r.img.onload = () => { r.ready = true; draw(r, r.rest); };
  r.img.src = src;
  reels.add(r);
  return c;
}
function draw(r, i) {
  if (i === r.at) return;
  r.at = i;
  const { f, c } = r, g = c.getContext("2d");
  g.clearRect(0, 0, f.w, f.h);
  g.drawImage(r.img, i % f.cols * f.w, Math.floor(i / f.cols) * f.h, f.w, f.h, 0, 0, f.w, f.h);
}
let before = 0;
(function step(now = 0) {
  requestAnimationFrame(step);
  const dt = Math.min(100, now - before); before = now;
  for (const r of reels) {
    if (!r.c.isConnected) { if (r.seen) reels.delete(r); continue; }
    r.seen = true;
    if (!r.ready || r.f.n < 2) continue;
    if (calmly.matches || !r.when()) { r.t = 0; draw(r, r.rest); continue; }
    r.t += dt / 1000;
    // play, then settle on the fullest moment for a while
    const len = r.f.n / r.f.fps, t = r.t % (len + r.wait);
    draw(r, t < len ? Math.floor(t * r.f.fps) : r.wait > 1 ? r.rest : r.f.n - 1);
  }
})();
