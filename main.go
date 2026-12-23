package main

// Kimi's Mod Loader. One program: a small server only this computer can reach,
// and a window onto it.

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const version = "0.7.0"

const mainName = "KimisModLoader"

var alwaysElevate string // set at build time to test the administrator path

//go:embed ui
var ui embed.FS

func main() {
	if len(os.Args) == 3 && os.Args[1] == "--commit" {
		var p plan
		o := outcome{Failed: map[string]string{"": "the install plan could not be read"}}
		if b, err := os.ReadFile(filepath.Join(os.Args[2], "plan.json")); err == nil && json.Unmarshal(b, &p) == nil {
			o = runPlan(p)
		}
		b, _ := json.Marshal(o)
		writeFile(filepath.Join(os.Args[2], "result.json"), b)
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "--check" { // an update asking whether it runs here
		if _, err := fs.Stat(ui, "ui/index.html"); err == nil {
			os.WriteFile(os.Args[2], []byte(version), 0o644)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--watch" {
		watch()
		return
	}
	var link *Link
	if len(os.Args) == 2 && isLink(os.Args[1]) {
		l, err := parseLink(os.Args[1])
		if err != nil {
			fatal(sentence(err.Error()) + ".")
		}
		link = l
	}
	// after an update, the new version takes over the window that is open
	resume := strings.SplitN(os.Getenv("KML_RESUME"), "|", 2)
	os.Unsetenv("KML_RESUME")
	first, _ := claim(mainName)
	for i := 0; !first && len(resume) == 2 && i < 100; i++ {
		time.Sleep(150 * time.Millisecond)
		first, _ = claim(mainName)
	}
	if !first {
		s := ""
		if link != nil {
			s = os.Args[1]
		}
		if handOver(s) != nil {
			fatal("Kimi's Mod Loader is already open.")
		}
		raise()
		return
	}
	e, err := openEngine(dataDir())
	if err != nil {
		fatal("Kimi's Mod Loader could not start.\n\n" + err.Error())
	}
	addr := "127.0.0.1:0"
	if p := os.Getenv("KML_PORT"); p != "" {
		addr = "127.0.0.1:" + p
	}
	var l net.Listener
	if len(resume) == 2 && strings.HasPrefix(resume[0], "127.0.0.1:") {
		for i := 0; i < 40; i++ {
			if l, err = net.Listen("tcp", resume[0]); err == nil {
				break
			}
			time.Sleep(150 * time.Millisecond)
		}
	}
	took := l != nil
	if !took {
		l, err = net.Listen("tcp", addr)
	}
	if err != nil {
		fatal("Kimi's Mod Loader could not start.\n\n" + err.Error())
	}
	k := make([]byte, 16)
	rand.Read(k)
	key := hex.EncodeToString(k)
	if took {
		key = resume[1]
	}
	s := &server{e: e, key: key, host: l.Addr().String(), link: link}
	go http.Serve(l, s.routes())
	leaveNote(s.host, key)
	defer os.Remove(hereFile())
	if exe, err := thisProgram(); err == nil {
		go sweep(exe)
		registerLinks(exe)
		if watching() { // the program may have been moved since
			setWatch(exe, true)
		}
	}
	if took {
		s.waitForClose()
		return
	}
	if err := openWindow("http://" + s.host + "/?k=" + key); err != nil {
		fatal("No browser could be opened.\n\n" + err.Error())
	}
	s.waitForClose()
}

type server struct {
	e         *Engine
	key, host string
	open      atomic.Int32
	busy      atomic.Int32

	mu   sync.Mutex
	link *Link        // one the page has yet to follow
	news atomic.Int32 // goes up when the page should look again
}

func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// The program ends when its window does. A page keeps one request open for as
// long as it lives.
func (s *server) waitForClose() {
	if os.Getenv("KML_STAY") != "" {
		select {}
	}
	last := time.Now().Add(50 * time.Second) // time for the first window to load
	for {
		time.Sleep(time.Second)
		if s.open.Load() > 0 || s.busy.Load() > 0 {
			last = time.Now()
		} else if time.Since(last) > 6*time.Second {
			return
		}
	}
}

func reply(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]string{"error": sentence(err.Error())})
		return
	}
	json.NewEncoder(w).Encode(v)
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	// Windows keeps its own list of file types, and other programs edit it
	for x, t := range map[string]string{".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".html": "text/html; charset=utf-8",
		".mp3": "audio/mpeg", ".png": "image/png", ".webp": "image/webp", ".woff2": "font/woff2"} {
		mime.AddExtensionType(x, t)
	}
	static, _ := fs.Sub(ui, "ui")
	files := http.FileServer(http.FS(static))
	mux.Handle("/", files)
	post := func(p string, f func(r *http.Request, in map[string]string) (any, error)) {
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" {
				w.WriteHeader(405)
				return
			}
			s.busy.Add(1)
			defer s.busy.Add(-1)
			in := map[string]string{}
			if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in)
			}
			v, err := f(r, in)
			reply(w, v, err)
		})
	}
	mux.HandleFunc("/api/live", func(w http.ResponseWriter, r *http.Request) {
		s.open.Add(1)
		defer s.open.Add(-1)
		w.Header().Set("Content-Type", "text/event-stream")
		seen, was := s.news.Load(), s.replaced()
		for i := 0; ; i++ {
			msg := ""
			if n := s.news.Load(); n != seen {
				seen, msg = n, "data: look\n\n"
			}
			if i%20 == 19 { // has Steam replaced anything?
				if now := s.replaced(); now != was {
					was, msg = now, "data: look\n\n"
				}
			}
			if msg == "" && i%10 == 0 {
				msg = ": here\n\n"
			}
			if msg != "" {
				if _, err := io.WriteString(w, msg); err != nil {
					return
				}
				w.(http.Flusher).Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(500 * time.Millisecond):
			}
		}
	})
	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) { reply(w, s.state(), nil) })
	mux.HandleFunc("/api/catalogue", func(w http.ResponseWriter, r *http.Request) {
		cached.mu.Lock()
		cached.c = nil
		cached.mu.Unlock()
		c, err := s.e.fetchCatalogueCached()
		if err == errNotThere {
			reply(w, map[string]any{"mods": []any{}, "empty": true}, nil)
			return
		}
		reply(w, c, err)
	})
	mux.HandleFunc("/api/preview", func(w http.ResponseWriter, r *http.Request) {
		s.e.mu.Lock()
		m := s.e.mods[r.URL.Query().Get("id")]
		s.e.mu.Unlock()
		if m == nil || m.Preview == "" {
			w.WriteHeader(404)
			return
		}
		http.ServeFile(w, r, filepath.Join(m.dir, m.Preview))
	})
	// pictures in the catalogue come through here, so the page itself never
	// talks to the internet
	mux.HandleFunc("/api/picture", func(w http.ResponseWriter, r *http.Request) {
		c, err := s.e.fetchCatalogueCached()
		if err == nil {
			for _, l := range c.Mods {
				if l.ID != r.URL.Query().Get("id") {
					continue
				}
				f := l.Face
				for _, c := range l.Colors {
					if c.Name == r.URL.Query().Get("color") && c.Face != nil {
						f = c.Face
					}
				}
				if l.Preview == "" && f != nil {
					if b, err := fetch(f.File, 4<<20); err == nil && isWebp(b) {
						w.Header().Set("Content-Type", "image/webp")
						w.Header().Set("Cache-Control", "max-age=3600")
						w.Write(b)
						return
					}
				}
				if l.Preview != "" {
					if b, err := fetch(l.Preview, 12<<20); err == nil && isPicture(l.Preview, b) {
						w.Header().Set("Content-Type", http.DetectContentType(b))
						w.Header().Set("Cache-Control", "max-age=3600")
						w.Write(b)
						return
					}
				}
			}
		}
		w.WriteHeader(404)
	})
	mux.HandleFunc("/api/art", func(w http.ResponseWriter, r *http.Request) {
		b, ids, err := s.e.Art(r.URL.Query().Get("id"), r.URL.Query().Get("color"), r.URL.Query().Get("path"))
		if err != nil {
			reply(w, nil, err)
			return
		}
		j, _ := json.Marshal(ids)
		w.Header().Set("X-Changed", string(j))
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(b)
	})
	mux.HandleFunc("/api/file", func(w http.ResponseWriter, r *http.Request) {
		s.e.mu.Lock()
		m, p := s.e.mods[r.URL.Query().Get("id")], r.URL.Query().Get("path")
		if m != nil {
			m = m.in(r.URL.Query().Get("color"))
		}
		ok := m != nil && m.hasFile(p)
		s.e.mu.Unlock()
		if !ok {
			w.WriteHeader(404)
			return
		}
		if !strings.HasPrefix(p, "faces/") {
			p = "files/" + p
		}
		http.ServeFile(w, r, m.at(p))
	})
	mux.HandleFunc("/api/pending", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		l := s.link
		s.link = nil
		s.mu.Unlock()
		reply(w, map[string]any{"link": l}, nil)
	})
	mux.HandleFunc("/api/newest", func(w http.ResponseWriter, r *http.Request) {
		n, err := s.e.checkUpdate()
		reply(w, map[string]any{"update": n}, err)
	})
	post("/api/link", func(_ *http.Request, in map[string]string) (any, error) {
		if in["link"] != "" {
			l, err := parseLink(in["link"])
			if err != nil {
				return nil, err
			}
			s.mu.Lock()
			s.link = l
			s.mu.Unlock()
			s.news.Add(1)
		}
		return 1, nil
	})
	post("/api/update", func(_ *http.Request, _ map[string]string) (any, error) {
		n, err := s.e.checkUpdate()
		if err != nil {
			return nil, err
		}
		if n == nil {
			return nil, errors.New("this is already the newest version")
		}
		exe, err := thisProgram()
		if err != nil {
			return nil, err
		}
		if err := installUpdate(n, exe); err != nil {
			return nil, err
		}
		c := exec.Command(exe)
		c.Env = append(os.Environ(), "KML_RESUME="+s.host+"|"+s.key)
		if err := c.Start(); err != nil {
			os.Remove(exe)
			os.Rename(exe+".old", exe)
			return nil, errors.New("the new version would not open, so the old one was kept")
		}
		go func() { // answer the page first
			time.Sleep(600 * time.Millisecond)
			s.e.mu.Lock() // and never leave in the middle of something
			os.Exit(0)
		}()
		return n, nil
	})
	post("/api/part", func(_ *http.Request, in map[string]string) (any, error) {
		return 1, s.e.SetPart(in["id"], in["part"], in["on"] == "1", in["swap"] == "1")
	})
	post("/api/loadout/save", func(_ *http.Request, in map[string]string) (any, error) {
		return 1, s.e.SaveLoadout(in["name"], in["was"], in["keep"] == "1")
	})
	post("/api/loadout/use", func(_ *http.Request, in map[string]string) (any, error) {
		gone, err := s.e.UseLoadout(in["name"])
		return map[string]any{"gone": gone}, err
	})
	post("/api/loadout/delete", func(_ *http.Request, in map[string]string) (any, error) {
		return 1, s.e.DeleteLoadout(in["name"])
	})
	post("/api/restore", func(_ *http.Request, _ map[string]string) (any, error) { return s.e.Restore() })
	post("/api/watch", func(_ *http.Request, in map[string]string) (any, error) {
		exe, err := thisProgram()
		if err != nil {
			return nil, err
		}
		return 1, setWatch(exe, in["on"] == "1")
	})
	post("/api/setfaces", func(r *http.Request, _ map[string]string) (any, error) {
		if err := r.ParseMultipartForm(40 << 20); err != nil {
			return nil, err
		}
		var fs []Face
		if err := json.Unmarshal([]byte(r.FormValue("faces")), &fs); err != nil {
			return nil, err
		}
		var pics [][]byte
		for _, h := range r.MultipartForm.File["pic"] {
			f, err := h.Open()
			if err != nil {
				return nil, err
			}
			b, err := io.ReadAll(io.LimitReader(f, 5<<20))
			f.Close()
			if err != nil {
				return nil, err
			}
			pics = append(pics, b)
		}
		return 1, s.e.SetFaces(r.FormValue("id"), r.FormValue("color"), r.FormValue("hex"), fs, pics)
	})
	post("/api/addface", func(r *http.Request, _ map[string]string) (any, error) {
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			return nil, err
		}
		var f Face
		if err := json.Unmarshal([]byte(r.FormValue("face")), &f); err != nil {
			return nil, err
		}
		p, _, err := r.FormFile("pic")
		if err != nil {
			return nil, err
		}
		defer p.Close()
		b, err := io.ReadAll(io.LimitReader(p, 5<<20))
		if err != nil {
			return nil, err
		}
		return 1, s.e.AddFace(r.FormValue("id"), r.FormValue("color"), f, b)
	})
	mux.HandleFunc("/api/original", func(w http.ResponseWriter, r *http.Request) {
		b, err := s.e.Original(r.URL.Query().Get("path"))
		if err != nil {
			reply(w, nil, err)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		if isPicture(r.URL.Query().Get("path"), b) {
			w.Header().Set("Content-Type", http.DetectContentType(b))
		}
		w.Write(b)
	})
	post("/api/import", func(r *http.Request, _ map[string]string) (any, error) {
		mr, err := r.MultipartReader()
		if err != nil {
			return nil, err
		}
		var fs []dropped
		name, total := "", 0
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			b, err := io.ReadAll(io.LimitReader(p, maxFile+1))
			if err != nil {
				return nil, err
			}
			if p.FormName() == "path" {
				name = string(b)
				continue
			}
			if total += len(b); total > maxTotal {
				return nil, errTooBig
			}
			fs = append(fs, dropped{strings.ReplaceAll(name, "\\", "/"), b})
		}
		if len(fs) == 0 {
			return nil, errNothing
		}
		ids, notes, err := s.e.Import(fs)
		return map[string]any{"ids": ids, "notes": notes}, err
	})
	post("/api/setpreview", func(r *http.Request, _ map[string]string) (any, error) {
		b, err := io.ReadAll(io.LimitReader(r.Body, 13<<20))
		if err != nil {
			return nil, err
		}
		return 1, s.e.SetPreview(r.URL.Query().Get("id"), r.URL.Query().Get("name"), b)
	})
	post("/api/toggle", func(_ *http.Request, in map[string]string) (any, error) {
		return 1, s.e.Toggle(in["id"], in["on"] == "1")
	})
	post("/api/color", func(_ *http.Request, in map[string]string) (any, error) {
		return 1, s.e.SetColor(in["id"], in["color"])
	})
	post("/api/rename", func(_ *http.Request, in map[string]string) (any, error) {
		id, err := s.e.Rename(in["id"], in["name"])
		return map[string]string{"id": id}, err
	})
	post("/api/remove", func(_ *http.Request, in map[string]string) (any, error) { return 1, s.e.Remove(in["id"]) })
	post("/api/apply", func(_ *http.Request, in map[string]string) (any, error) {
		s.e.mu.Lock()
		o := append([]string{}, s.e.st.Order...)
		s.e.mu.Unlock()
		if in["clean"] == "1" {
			o = nil
		}
		return s.e.Apply(o)
	})
	post("/api/get", func(_ *http.Request, in map[string]string) (any, error) {
		c, err := s.e.fetchCatalogueCached()
		if err != nil {
			return nil, err
		}
		for _, l := range c.Mods {
			if l.ID == in["id"] {
				id, err := s.e.download(l)
				return map[string]string{"id": id}, err
			}
		}
		return nil, errNotThere
	})
	post("/api/share", func(_ *http.Request, in map[string]string) (any, error) {
		p, err := s.e.Share(Details{in["id"], in["name"], in["author"], in["version"], in["note"]})
		if err == nil {
			openPath(shareDir())
		}
		return map[string]string{"path": p}, err
	})
	post("/api/game", func(_ *http.Request, in map[string]string) (any, error) { return 1, s.e.SetGame(in["path"]) })
	post("/api/quiet", func(_ *http.Request, in map[string]string) (any, error) {
		s.e.mu.Lock()
		defer s.e.mu.Unlock()
		s.e.st.Quiet = in["on"] == "1"
		return 1, s.e.save()
	})
	post("/api/play", func(_ *http.Request, _ map[string]string) (any, error) {
		return 1, openPath("steam://rungameid/291550")
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; form-action 'none'; base-uri 'none'")
		// Another website must not be able to drive this: it would have to know
		// both the port and the key.
		if r.Host != s.host {
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == "/" && r.URL.Query().Get("k") == s.key {
			http.SetCookie(w, &http.Cookie{Name: "kml", Value: s.key, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, "/", 302)
			return
		}
		c, err := r.Cookie("kml")
		if err != nil || c.Value != s.key {
			w.WriteHeader(403)
			io.WriteString(w, "Open Kimi's Mod Loader from its icon.")
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+s.host {
			w.WriteHeader(403)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

type modView struct {
	*Mod
	Kind    string   `json:"kind"`
	Layout  bool     `json:"layout"`
	On      bool     `json:"on"`
	Applied bool     `json:"applied"`
	Stars   []star   `json:"stars"`
	Parts   []string `json:"parts"`
	Off     []string `json:"off"` // the parts left out
}
type star struct {
	Path string `json:"path"`
	N    int    `json:"n"`
	Part string `json:"part"`
}

type loadoutView struct {
	Name string   `json:"name"`
	Now  bool     `json:"now"` // it is what is chosen at the moment
	Mods []inLook `json:"mods"`
}
type inLook struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Color string   `json:"color,omitempty"`
	Parts []string `json:"parts"`
	Gone  bool     `json:"gone,omitempty"`
}

// replaced says whether Steam has put its own files over any mod.
func (s *server) replaced() bool {
	s.e.mu.Lock()
	defer s.e.mu.Unlock()
	return s.e.updated()
}

func (s *server) state() any {
	e := s.e
	e.mu.Lock()
	defer e.mu.Unlock()
	ms := []modView{}
	for _, m := range e.mods {
		v := modView{Mod: m, Kind: m.kind(), Layout: m.layout(), On: has(e.st.Order, m.ID), Applied: has(e.st.Applied, m.ID), Stars: []star{}, Parts: m.parts(), Off: append([]string{}, e.st.Off[m.ID]...)}
		for _, p := range m.Patches {
			v.Stars = append(v.Stars, star{p.Path, p.Shapes, partOf(p.Path)})
		}
		for _, p := range m.Files {
			v.Stars = append(v.Stars, star{p, 1, partOf(p)})
		}
		for _, x := range m.Stages {
			v.Stars = append(v.Stars, star{"Stage: " + x.Name, 1, "Maps"})
		}
		ms = append(ms, v)
	}
	sort.Slice(ms, func(i, j int) bool { return strings.ToLower(ms[i].Name) < strings.ToLower(ms[j].Name) })
	mt := e.meets(e.st.Order, e.st.Off)
	changes := 0
	for id := range e.mods {
		if has(e.st.Order, id) != has(e.st.Applied, id) || (has(e.st.Applied, id) && (e.st.Wore[id] != e.mods[id].Color || strings.Join(e.st.WoreOff[id], "|") != strings.Join(e.st.Off[id], "|"))) {
			changes++
		}
	}
	if changes == 0 && strings.Join(e.st.Order, "|") != strings.Join(e.st.Applied, "|") {
		for _, m := range mt { // the order only matters where two mods want the same thing
			if m.Count > 0 {
				changes = 1
			}
		}
	}
	updated := e.updated()
	if changes == 0 && (updated || e.st.Partial) {
		changes = 1
	}
	now, ls := e.look(), []loadoutView{}
	for _, l := range e.st.Loadouts {
		v := loadoutView{Name: l.Name, Now: e.same(now, l.Look), Mods: []inLook{}}
		for _, id := range l.Order {
			x := inLook{ID: id, Name: l.Names[id], Color: l.Colors[id], Parts: []string{}, Gone: true}
			if m := e.mods[id]; m != nil {
				x.Name, x.Gone = m.Name, false
				for _, p := range m.parts() {
					if !has(l.Off[id], p) {
						x.Parts = append(x.Parts, p)
					}
				}
			}
			v.Mods = append(v.Mods, x)
		}
		ls = append(ls, v)
	}
	return map[string]any{"loadouts": ls, "canWatch": canWatch, "watch": watching(), "version": version, "game": e.st.Game, "mods": ms, "meets": mt, "order": append([]string{}, e.st.Order...), "partOrder": partOrder, "quiet": e.st.Quiet,
		"changes": changes, "updated": updated, "installed": len(e.st.Installed), "applied": len(e.st.Applied)}
}
