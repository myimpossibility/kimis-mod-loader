"use strict";
/* Loadouts, picking parts from different mods, settings, and the loader's own
   updates. */

const faceName = { Dashes: "Wall Slip Jump Dust", "Dodges & chasedodges": "Dodge", "Hit effects": "Hit: Explosion", Weapons: "Weapons and parts" };
/* The picture of one part of a mod, in one of its colors. */
function partFace(m, part, color, when) {
  const c = color && m.colors?.find(x => x.name === color), w = c ? { ...m, color: c.name, faces: c.faces } : m;
  if (!w.faces?.length) return null;
  let i = w.faces.findIndex(f => f.part === part);
  if (i < 0) i = w.faces.findIndex(f => f.name === faceName[part]);
  if (i < 0 && m.parts.length === 1) i = 0;
  return i < 0 ? null : clipOf(w, i, when, 2);
}
const wearing = (m, p) => m.on && m.parts.includes(p) && !m.off.includes(p);

function partSwitch(m, p) {
  const on = wearing(m, p), b = el("button", { className: "sw", onclick: guard(async () => {
    await api("part", { id: m.id, part: p, on: on ? "0" : "1" }); await load();
    [...document.querySelectorAll("#panel .phead .sw")].find(x => x.dataset.part === p)?.focus();
  }) });
  b.dataset.part = p;
  b.setAttribute("role", "switch"); b.setAttribute("aria-checked", on); b.setAttribute("aria-label", `${p} from ${m.name}`);
  return b;
}

function drawSets() {
  const box = $("sets"), at = document.activeElement?.dataset?.k, top = box.scrollTop;
  if (!st.mods.length) {
    box.replaceChildren(el("div", { className: "empty" }, lone(), el("h2", { textContent: "Nothing to combine yet" }),
      el("p", { textContent: "Add a mod or two first. Then you can pick parts from each and save the result as a loadout." }),
      el("button", { className: "go", textContent: "Open the catalogue", onclick: () => show("cat") })));
    return;
  }
  const key = (b, k) => { b.dataset.k = k; return b; };
  const none = !st.order.length;
  const card = l => {
    const seen = new Set(), pics = [];
    for (const p of st.partOrder) for (const x of l.mods) {
      const m = !x.gone && x.parts.includes(p) && !seen.has(p) && pics.length < 3 && mod(x.id);
      const f = m && partFace(m, p, x.color, () => c.matches(":hover,:focus-within"));
      if (f) { seen.add(p); pics.push(f); }
    }
    const list = l.mods.map(x => x.name + (x.gone ? " (deleted)" : x.color ? ` in ${x.color.toLowerCase()}` : "") + (!x.gone && mod(x.id).parts.length > x.parts.length ? ` (${x.parts.map(p => listed(["", p]).slice(2)).join(", ")})` : ""));
    const c = el("article", { className: "set" + (l.now ? " now" : "") },
      el("div", { className: "trio" }, ...pics), el("b", { textContent: l.name }), el("p", { textContent: list.join(", ") }),
      el("div", { className: "acts" }, useBtn(l.name, l.now),
        key(el("button", { className: "quiet", textContent: "Rename", onclick: () => nameSet(l.name) }), "r" + l.name),
        !l.now && !none && key(el("button", { className: "quiet", textContent: "Replace", title: "Replace it with the mods that are on now", onclick: () => ask(`Replace ${l.name}?`, "It will hold the mods that are switched on now instead.", "Replace it", async () => { await api("loadout/save", { name: l.name, was: l.name }); await load(); }) }), "p" + l.name),
        key(el("button", { className: "quiet", textContent: "Delete", onclick: () => ask(`Delete ${l.name}?`, "Only the loadout goes. The mods in it stay in your library.", "Delete", async () => { await api("loadout/delete", { name: l.name }); await load(); }) }), "d" + l.name)));
    return c;
  };
  const useBtn = (name, now) => now && !st.changes ? el("span", { className: "have", textContent: "In the game" })
    : key(el("button", { className: "line", textContent: "Use", onclick: () => useSet(name) }), "u" + name);
  const bare = el("article", { className: "set" + (none ? " now" : "") }, el("div", { className: "trio" }, lone()), el("b", { textContent: "No mods" }), el("p", { textContent: "The plain game." }), el("div", { className: "acts" }, useBtn("", none)));
  const isNew = !none && !st.loadouts.some(l => l.now);
  const rows = st.partOrder.map(p => [p, st.mods.filter(m => m.parts.includes(p))]).filter(r => r[1].length);
  box.replaceChildren(
    el("div", { className: "shead" }, el("h2", { textContent: "Your loadouts" }), isNew && key(el("button", { className: "go", textContent: "Save what is on now", onclick: () => nameSet() }), "save")),
    el("p", { className: "lead", textContent: st.loadouts.length ? "Use puts a whole set in the game in one go." : "Pick parts below, then save the set. After that you can swap to it in one go." }),
    el("div", { className: "setlist" }, ...st.loadouts.map(card), bare),
    el("h2", { textContent: "Mix" }),
    el("p", { className: "lead", textContent: "Pick each part from any of your mods. Choosing one switches off whatever it would cover." }),
    ...rows.map(([p, ms]) => {
      const g = el("div", { className: "row" }, el("h3", { textContent: p }), el("div", { className: "picks" }, ...ms.map(m => {
        const on = wearing(m, p);
        const b = key(el("button", { className: "one", onclick: guard(async () => { await api("part", { id: m.id, part: p, on: on ? "0" : "1", swap: "1" }); await load(); }) }), p + m.id);
        b.setAttribute("role", "checkbox"); b.setAttribute("aria-checked", on); b.setAttribute("aria-label", `${p} from ${m.name}`);
        b.append(orbit(m.id + p), partFace(m, p, m.color, () => on || b.matches(":hover,:focus-visible")) || "", el("span", { textContent: m.name }));
        return el("div", {}, b, m.colors && on && swatches(m.name, m.colors, m.color, c => paint1(m, c)));
      })));
      return g;
    }));
  box.scrollTop = top;
  if (at) [...box.querySelectorAll("[data-k]")].find(x => x.dataset.k === at)?.focus({ preventScroll: true });
}
/* A ring with one star on it, lit when that part is worn. */
function orbit(id) {
  const t = rng(id)() * 6.283, s = S("svg", { viewBox: "0 0 180 116", "aria-hidden": "true" }), x = 90 + Math.cos(t) * 84, y = 58 + Math.sin(t) * 52;
  s.append(S("ellipse", { class: "l", cx: 90, cy: 58, rx: 84, ry: 52 }), S("circle", { class: "h", cx: x, cy: y, r: 17 }), S("circle", { class: "s", cx: x, cy: y, r: 4.2 }));
  return s;
}

function nameSet(was) {
  form(was ? "Rename " + was : "Save this loadout", was ? "Only its name changes." : `It keeps the ${many(st.order.length, "mod")} switched on now, with their colors and parts.`,
    [["name", "Name", was || "", 0, 40]], was ? "Save name" : "Save", async v => { await api("loadout/save", { name: v.name, ...(was ? { was, keep: "1" } : {}) }); await load(); });
  $("dlg").querySelector("input").required = true;
}
const useSet = name => guard(async () => {
  const r = await api("loadout/use", { name });
  await load();
  if (st.changes) { chime(); await apply(false)(); }
  if (r.gone.length) say(`${name} also had ${r.gone.join(", ")}, which you have deleted.`);
})();

/* ---------------- settings and updates ---------------- */

function prefs() {
  const d = $("dlg"), line = (title, text, act) => el("div", { className: "pref" }, el("div", {}, el("b", { textContent: title }), el("small", { textContent: text })), act);
  const err = el("p", { className: "err" }); err.setAttribute("role", "alert");
  const safe = f => async (...a) => { try { err.textContent = ""; await f(...a); } catch (x) { err.textContent = x.message; } };
  const watch = el("button", { className: "sw" });
  watch.setAttribute("role", "switch"); watch.setAttribute("aria-label", "Watch for Brawlhalla updates"); watch.setAttribute("aria-checked", st.watch);
  watch.onclick = safe(async () => { await api("watch", { on: st.watch ? "0" : "1" }); await load(); watch.setAttribute("aria-checked", st.watch); });
  const said = "This is version " + st.version + ".";
  const ver = line("The loader itself", said, el("button", { className: "line", textContent: "Check for updates", onclick: safe(async e => {
    const b = e.target, note = ver.querySelector("small"); b.disabled = true; note.textContent = "Looking…";
    try { await lookForUpdate(true); note.textContent = newest ? `Version ${newest.version} is ready.` : said + " It is the newest."; if (newest) offerUpdate(); }
    catch (x) { note.textContent = said; throw x; } finally { b.disabled = false; }
  }) }));
  if (d.open) d.close();
  d.replaceChildren(el("div", { className: "prefs" }, el("h2", { textContent: "Settings" }),
    st.canWatch && line("Watch for Brawlhalla updates", "Starts quietly with Windows. When an update takes your mods out, it offers to put them back, even while the loader is closed.", watch),
    line("Brawlhalla folder", st.game || "Not found yet", el("button", { className: "line", textContent: "Change", onclick: folder })), ver, err,
    el("div", { className: "btns" }, el("button", { className: "quiet", textContent: "Close", onclick: () => d.close() }))));
  d.showModal();
}

let newest = null;
async function lookForUpdate(asked) {
  try { newest = (await api("newest")).update; } catch (e) { if (asked === true) throw e; return; }
  $("news").hidden = !newest;
  if (newest) { $("news").textContent = `Version ${newest.version} is ready`; $("news").onclick = offerUpdate; }
}
function offerUpdate() {
  const n = newest, list = el("ul", { className: "notes" }, ...(n.notes || []).slice(0, 8).map(t => el("li", { textContent: t })));
  form(`Update to ${n.version}?`, `The loader downloads it${n.size ? ` (${size(n.size)})` : ""}, checks it, and opens again by itself. Your mods and loadouts stay as they are.`, [], "Update now", async () => {
    await working("Getting the new version…", async () => {
      await api("update", {});
      $("work").querySelector("p").textContent = "Opening the new version…";
      for (let i = 0; i < 100; i++) {
        await new Promise(y => setTimeout(y, 400));
        const v = await fetch("/api/state").then(r => r.json()).catch(() => null);
        if (v?.version === n.version) { location.reload(); await new Promise(() => { }); }
      }
      throw new Error("The new version is in place, but this window lost it. Close this and open the loader again.");
    });
  }, list);
}
