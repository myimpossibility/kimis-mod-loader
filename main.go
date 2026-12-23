package main

// Kimi's Mod Loader. One program: a small server only this computer can reach,
// and a window onto it.

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

const version = "0.6.0"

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
	if !onlyOne() {
		fatal("Kimi's Mod Loader is already open.")
	}
	e, err := openEngine(dataDir())
	if err != nil {
		fatal("Kimi's Mod Loader could not start.\n\n" + err.Error())
	}
	addr := "127.0.0.1:0"
	if p := os.Getenv("KML_PORT"); p != "" {
		addr = "127.0.0.1:" + p
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		fatal("Kimi's Mod Loader could not start.\n\n" + err.Error())
	}
	k := make([]byte, 16)
	rand.Read(k)
	key := hex.EncodeToString(k)
	s := &server{e: e, key: key, host: l.Addr().String()}
	go http.Serve(l, s.routes())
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
		msg := err.Error()
		if msg != "" {
			msg = strings.ToUpper(msg[:1]) + msg[1:]
		}
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]string{"error": msg})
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
		for {
			if _, err := io.WriteString(w, ": here\n\n"); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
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
}
type star struct {
	Path string `json:"path"`
	N    int    `json:"n"`
	Part string `json:"part"`
}

func (s *server) state() any {
	e := s.e
	e.mu.Lock()
	defer e.mu.Unlock()
	ms := []modView{}
	for _, m := range e.mods {
		v := modView{Mod: m, Kind: m.kind(), Layout: m.layout(), On: has(e.st.Order, m.ID), Applied: has(e.st.Applied, m.ID), Stars: []star{}, Parts: m.parts()}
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
	mt := e.meets(e.st.Order)
	changes := 0
	for id := range e.mods {
		if has(e.st.Order, id) != has(e.st.Applied, id) || (has(e.st.Applied, id) && e.st.Wore[id] != e.mods[id].Color) {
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
	return map[string]any{"version": version, "game": e.st.Game, "mods": ms, "meets": mt, "order": e.st.Order, "partOrder": partOrder, "quiet": e.st.Quiet,
		"changes": changes, "updated": updated, "installed": len(e.st.Installed), "applied": len(e.st.Applied)}
}
