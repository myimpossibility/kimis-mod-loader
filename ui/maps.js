"use strict";
/* The Maps tab: map mod packs, each branching into stages. Every preview is
   composited on a canvas from the stage's real layout (sent by the loader) and
   the pack's art, so it looks the way the game draws it. */

let mapsData = null;
const packNameOf = id => (mapsData?.packs || []).find(p => p.id === id)?.name || "";

async function drawMaps() {
  const box = $("maps");
  let d;
  try { d = mapsData || (mapsData = await api("maps")); }
  catch (e) { d = { packs: [], cards: [], error: e.message }; }
  d.packs = d.packs || []; d.cards = d.cards || [];
  if (!d.packs.length) {
    box.replaceChildren(el("div", { className: "empty" }, lone(),
      el("h2", { textContent: "No map packs yet" }),
      el("p", { textContent: "Add a pack of map art — a zip of stage folders and backgrounds — and each stage shows up here, ready to switch on." }),
      d.error ? el("p", { className: "err mid", textContent: d.error }) : "",
      el("button", { className: "go", textContent: "Add a map pack", onclick: addMapPack })));
    return;
  }
  const kids = [el("div", { className: "shead" }, el("h2", { textContent: "Map packs" }),
    el("button", { className: "go", textContent: "Add a pack", onclick: addMapPack }))];
  if (d.error) kids.push(el("p", { className: "err", textContent: d.error }));
  for (const pk of d.packs) {
    const mine = d.cards.filter(c => c.pack === pk.id);
    kids.push(el("h3", { className: "packname", textContent: pk.name }, el("small", { textContent: many(mine.length, "stage") })));
    const grid = el("div", { className: "mapgrid" });
    for (const c of mine) grid.append(mapCard(c));
    if (!mine.length) grid.append(el("p", { className: "lead", textContent: d.error || "None of this pack’s stages matched your game." }));
    kids.push(grid);
  }
  box.replaceChildren(...kids);
  lazyPreviews();
}

function mapCard(c) {
  const cv = el("canvas", { className: "mapcv", width: 480, height: 270 });
  cv._card = c;
  const others = c.packs.filter(p => p !== packNameOf(c.pack));
  const foot = el("div", { className: "mapfoot" },
    el("b", { textContent: c.name }),
    others.length ? el("small", { className: "alsoin", textContent: "also in " + others.join(", ") }) : "",
    c.active ? el("div", { className: "acts" }, el("span", { className: "have", textContent: "In the game" }),
      el("button", { className: "quiet", textContent: "Vanilla", onclick: guard(() => backStage(c)) }))
      : el("button", { className: "line", textContent: "Use", onclick: guard(() => useStage(c)) }));
  return el("article", { className: "mapcard" + (c.active ? " on" : "") }, el("div", { className: "cvwrap" }, cv), foot);
}

/* Draw a stage: background covers the frame, each piece lands at its world
   position mapped through the camera. */
async function renderPreview(cv) {
  const c = cv._card, ctx = cv.getContext("2d"), L = c.layout;
  let [CX, CY, CW, CH] = L.cam, aspect = cv.width / cv.height;
  if (CW / CH < aspect) { const nw = CH * aspect; CX -= (nw - CW) / 2; CW = nw; }
  else { const nh = CW / aspect; CY -= (nh - CH) / 2; CH = nh; }
  const s = cv.width / CW;
  const url = f => `/api/mapart?pack=${encodeURIComponent(c.pack)}&map=${encodeURIComponent(c.map)}&file=${encodeURIComponent(f)}`;
  const load = src => new Promise(r => { const i = new Image(); i.onload = () => r(i); i.onerror = () => r(null); i.src = src; });
  ctx.fillStyle = "#0c0c10"; ctx.fillRect(0, 0, cv.width, cv.height);
  if (L.bg) { const bg = await load(url(L.bg)); if (bg) { const sc = Math.max(cv.width / bg.width, cv.height / bg.height), w = bg.width * sc, h = bg.height * sc; ctx.drawImage(bg, (cv.width - w) / 2, (cv.height - h) / 2, w, h); } }
  for (const p of L.pieces) {
    const im = await load(url(p.file)); if (!im) continue;
    const pw = p.w * s, ph = p.h * s, cx = (p.x - CX) * s + pw / 2, cy = (p.y - CY) * s + ph / 2;
    ctx.save(); ctx.translate(cx, cy);
    if (p.rot) ctx.rotate(-p.rot * Math.PI / 180);
    ctx.scale(p.fx ? -1 : 1, p.fy ? -1 : 1);
    ctx.drawImage(im, -pw / 2, -ph / 2, pw, ph);
    ctx.restore();
  }
}
function lazyPreviews() {
  const io = new IntersectionObserver(es => { for (const e of es) if (e.isIntersecting) { io.unobserve(e.target); renderPreview(e.target); } }, { rootMargin: "200px" });
  document.querySelectorAll(".mapcv").forEach(cv => io.observe(cv));
}

const useStage = c => working(`Switching to ${c.name}…`, async () => {
  await api("mapapply", { map: c.map, pack: c.pack });
  mapsData = null; await drawMaps();
  say(`${c.name} is in the game. In Brawlhalla, back out of the map and open it again to see it — no restart needed.`);
});
const backStage = c => working(`Putting ${c.name} back…`, async () => {
  await api("maprestore", { map: c.map });
  mapsData = null; await drawMaps();
  say(`${c.name} is back to the game's own art.`);
});

function addMapPack() {
  const inp = el("input", { type: "file", accept: ".zip" });
  inp.style.display = "none";
  inp.onchange = () => {
    const file = inp.files[0]; inp.remove(); if (!file) return;
    const def = file.name.replace(/\.zip$/i, "");
    form("Name this map pack", "Usually whoever made it, like \u201cLuy\u2019s Map Mod Pack.\u201d", [["name", "Pack name", def, 0, 60]], "Add pack", async v => {
      await working(`Adding ${v.name}\u2026`, async () => {
        const r = await fetch(`/api/mappack?name=${encodeURIComponent(v.name)}`, { method: "POST", body: file });
        if (!r.ok) { const e = await r.json().catch(() => ({})); throw new Error(e.error || "that pack could not be added"); }
        mapsData = null; await drawMaps();
      });
      say(`${v.name} added.`);
    });
  };
  document.body.append(inp); inp.click();
}
