package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

type App struct {
	cfg    Config
	db     *DB
	syncer *Syncer
	cache  *Cache
	static fs.FS
	limits *limiter
}

var idRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func jerr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func validType(t string) string {
	if _, ok := materialLabels[t]; ok {
		return t
	}
	return ""
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/browse", a.browse)
	mux.HandleFunc("GET /api/home", a.home)
	mux.HandleFunc("GET /api/search", a.search)
	mux.HandleFunc("GET /api/files", a.filesByIDs)
	mux.HandleFunc("GET /api/files/{id}", a.fileInfo)
	mux.HandleFunc("POST /api/files/{id}/view", a.countView)
	mux.HandleFunc("GET /files/{id}/view", func(w http.ResponseWriter, r *http.Request) { a.serveFile(w, r, false) })
	mux.HandleFunc("GET /files/{id}/download", func(w http.ResponseWriter, r *http.Request) { a.serveFile(w, r, true) })
	mux.HandleFunc("GET /api/status", a.status)
	mux.HandleFunc("POST /api/admin/sync", a.adminSync)
	mux.HandleFunc("GET /api/admin/status", a.adminStatus)
	mux.HandleFunc("GET /admin", func(w http.ResponseWriter, r *http.Request) { a.page(w, r, "admin.html") })
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { a.page(w, r, "index.html") })
	mux.HandleFunc("GET /static/", a.staticFile)
	mux.HandleFunc("GET /favicon.svg", func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/static/favicon.svg"
		a.staticFile(w, r)
	})
	a.registerV1(mux)
	return a.cors(secure(mux))
}

func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; worker-src 'self' blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}

func (a *App) page(w http.ResponseWriter, r *http.Request, name string) {
	b, err := fs.ReadFile(a.static, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(b)
}

func (a *App) staticFile(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/static/")
	if name == "" || strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	b, err := fs.ReadFile(a.static, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ct := mime.TypeByExtension(name[strings.LastIndex(name, "."):])
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	if strings.HasPrefix(name, "vendor/") {
		w.Header().Set("Cache-Control", "public, max-age=604800")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.Write(b)
}

func (a *App) browse(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		id = "root"
	}
	if id != "root" && !idRe.MatchString(id) {
		jerr(w, 400, "bad id")
		return
	}
	node, err := a.db.getNode(id)
	if err != nil || !node.IsFolder {
		jerr(w, 404, "folder not found")
		return
	}
	sortBy := r.URL.Query().Get("sort")
	items, err := a.db.browse(id, validType(r.URL.Query().Get("type")), sortBy)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	writeJSON(w, 200, map[string]any{"node": node, "crumbs": a.db.breadcrumbs(id), "items": items})
}

func (a *App) home(w http.ResponseWriter, r *http.Request) {
	tr, _ := a.db.trending(8)
	rc, _ := a.db.recent(8)
	files, folders := a.db.totals()
	writeJSON(w, 200, map[string]any{
		"trending": tr, "recent": rc, "counts": a.db.materialCounts(),
		"labels": materialLabels, "files": files, "folders": folders,
	})
}

func (a *App) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if len(q) > 100 {
		q = q[:100]
	}
	items, err := a.db.search(q, validType(r.URL.Query().Get("type")), 100)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (a *App) filesByIDs(w http.ResponseWriter, r *http.Request) {
	var ids []string
	for _, id := range strings.Split(r.URL.Query().Get("ids"), ",") {
		if idRe.MatchString(id) && len(ids) < 100 {
			ids = append(ids, id)
		}
	}
	items, err := a.db.byIDs(ids)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (a *App) fileInfo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		jerr(w, 400, "bad id")
		return
	}
	n, err := a.db.getNode(id)
	if err != nil {
		jerr(w, 404, "not found")
		return
	}
	writeJSON(w, 200, map[string]any{"node": n, "crumbs": a.db.breadcrumbs(n.ParentID), "labels": materialLabels})
}

func (a *App) countView(w http.ResponseWriter, r *http.Request) {
	if id := r.PathValue("id"); idRe.MatchString(id) {
		a.db.bump(id, "views")
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) serveFile(w http.ResponseWriter, r *http.Request, download bool) {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	n, err := a.db.getNode(id)
	if err != nil || n.IsFolder {
		http.NotFound(w, r)
		return
	}
	path, err := a.cache.Path(r.Context(), n)
	if err != nil {
		log.Printf("serve %s: %v", id, err)
		http.Error(w, "This document is temporarily unavailable. Please try again shortly.", http.StatusBadGateway)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		http.Error(w, "unavailable", http.StatusBadGateway)
		return
	}
	defer f.Close()
	fi, _ := f.Stat()
	name := n.Name
	if !strings.HasSuffix(strings.ToLower(name), ".pdf") {
		name += ".pdf"
	}
	disp := "inline"
	if download {
		disp = "attachment"
		if r.Header.Get("Range") == "" {
			a.db.bump(id, "downloads")
		}
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": name}))
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

func (a *App) status(w http.ResponseWriter, r *http.Request) {
	files, folders := a.db.totals()
	h := a.db.syncHistory(1)
	var last any
	if len(h) > 0 {
		last = map[string]string{"finished": h[0].Finished, "status": h[0].Status}
	}
	writeJSON(w, 200, map[string]any{"files": files, "folders": folders, "last_sync": last,
		"syncing": a.syncer.Running(), "demo": a.cfg.Demo})
}

func (a *App) adminAuth(r *http.Request) bool {
	tok := r.Header.Get("X-Admin-Token")
	if tok == "" {
		tok = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	x, y := sha256.Sum256([]byte(tok)), sha256.Sum256([]byte(a.cfg.AdminToken))
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

func (a *App) adminOK(w http.ResponseWriter, r *http.Request) bool {
	if a.adminAuth(r) {
		return true
	}
	time.Sleep(500 * time.Millisecond) // slow down guessing
	jerr(w, 401, "invalid admin token")
	return false
}

func (a *App) adminSync(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	if !a.syncer.Start("manual") {
		jerr(w, 409, "a sync is already running")
		return
	}
	writeJSON(w, 202, map[string]string{"message": "sync started"})
}

func (a *App) adminStatus(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	files, folders := a.db.totals()
	writeJSON(w, 200, map[string]any{"files": files, "folders": folders, "syncing": a.syncer.Running(),
		"history": a.db.syncHistory(10), "interval_minutes": int(a.cfg.Interval.Minutes()),
		"drive_configured": a.syncer.src != nil, "demo": a.cfg.Demo})
}

func fsReadFile(f fs.FS, name string) ([]byte, error) { return fs.ReadFile(f, name) }
