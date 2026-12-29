package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type App struct {
	cfg        Config
	db         *DB
	syncer     *Syncer
	cache      *Cache
	static     fs.FS
	etags      sync.Map // static file name -> content-hash ETag
	limits     *limiter
	authLimits *limiter
	g          googleState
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
	if typeLabel(t) != "" {
		return t
	}
	return ""
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/browse", a.browse)
	mux.HandleFunc("GET /api/home", a.home)
	mux.HandleFunc("GET /api/explore", a.explore)
	mux.HandleFunc("GET /api/search", a.search)
	mux.HandleFunc("GET /api/files", a.filesByIDs)
	mux.HandleFunc("GET /api/files/{id}", a.fileInfo)
	mux.HandleFunc("POST /api/files/{id}/view", a.countView)
	mux.HandleFunc("GET /files/{id}/view", func(w http.ResponseWriter, r *http.Request) { a.serveFile(w, r, false) })
	mux.HandleFunc("GET /files/{id}/download", func(w http.ResponseWriter, r *http.Request) { a.serveFile(w, r, true) })
	mux.HandleFunc("GET /api/status", a.status)
	mux.HandleFunc("POST /api/auth/register", a.register)
	mux.HandleFunc("POST /api/auth/login", a.login)
	mux.HandleFunc("POST /api/auth/logout", a.logout)
	mux.HandleFunc("POST /api/auth/admin-login", a.adminPasswordLogin)
	mux.HandleFunc("POST /api/auth/admin-otp/request", a.otpRequest)
	mux.HandleFunc("POST /api/auth/admin-otp/verify", a.otpVerify)
	mux.HandleFunc("GET /api/auth/me", a.me)
	mux.HandleFunc("POST /api/auth/password", a.authed(a.changePassword))
	mux.HandleFunc("GET /api/me/progress", a.authed(a.getProgress))
	mux.HandleFunc("PUT /api/me/progress/{id}", a.authed(a.putProgress))
	mux.HandleFunc("GET /api/notices", a.publicNotices)
	mux.HandleFunc("GET /api/types", a.publicTypes)
	mux.HandleFunc("POST /api/admin/types", a.adminAddType)
	mux.HandleFunc("PUT /api/admin/types/{key}", a.adminRenameType)
	mux.HandleFunc("DELETE /api/admin/types/{key}", a.adminDeleteType)
	mux.HandleFunc("GET /api/admin/notices", a.adminListNotices)
	mux.HandleFunc("POST /api/admin/notices", a.adminAddNotice)
	mux.HandleFunc("DELETE /api/admin/notices/{id}", a.adminDeleteNotice)
	mux.HandleFunc("POST /api/admin/notices/{id}/pin", a.adminPinNotice)
	mux.HandleFunc("GET /api/admin/students", a.adminStudents)
	mux.HandleFunc("GET /api/admin/staff", a.adminListStaff)
	mux.HandleFunc("POST /api/admin/staff", a.adminAddStaff)
	mux.HandleFunc("DELETE /api/admin/staff/{id}", a.adminDeleteStaff)
	mux.HandleFunc("GET /api/admin/catalog", a.adminCatalog)
	mux.HandleFunc("POST /api/admin/catalog", a.adminCatalogAdd)
	mux.HandleFunc("GET /api/admin/uploads", a.adminListUploads)
	mux.HandleFunc("POST /api/admin/uploads", a.adminUpload)
	mux.HandleFunc("DELETE /api/admin/uploads/{id}", a.adminDeleteUpload)
	mux.HandleFunc("GET /api/admin/me", a.adminMe)
	mux.HandleFunc("GET /api/admin/tokens", a.adminListTokens)
	mux.HandleFunc("POST /api/admin/tokens", a.adminCreateToken)
	mux.HandleFunc("DELETE /api/admin/tokens/{id}", a.adminRevokeToken)
	mux.HandleFunc("GET /api/admin/library", a.adminLibrary)
	mux.HandleFunc("PUT /api/admin/library/{id}", a.adminAssign)
	mux.HandleFunc("DELETE /api/admin/library/{id}", a.adminDeleteFile)
	mux.HandleFunc("GET /api/admin/overview", a.adminOverview)
	mux.HandleFunc("POST /api/admin/uploads/preview", a.adminUploadPreview)
	mux.HandleFunc("GET /api/admin/google", a.googleStatus)
	mux.HandleFunc("POST /api/admin/google/credentials", a.googleSaveCreds)
	mux.HandleFunc("DELETE /api/admin/google/credentials", a.googleClearCreds)
	mux.HandleFunc("POST /api/admin/google/connect", a.googleConnect)
	mux.HandleFunc("GET /api/admin/google/callback", a.googleCallback)
	mux.HandleFunc("GET /api/admin/google/folders", a.googleFolders)
	mux.HandleFunc("POST /api/admin/google/folder", a.googleSetFolder)
	mux.HandleFunc("POST /api/admin/google/disconnect", a.googleDisconnect)
	mux.HandleFunc("POST /api/admin/students/{id}/reset", a.adminResetPassword)
	mux.HandleFunc("DELETE /api/admin/students/{id}", a.adminDeleteStudent)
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
	a.serveStatic(w, r, name, "text/html; charset=utf-8", b)
}

// serveStatic sends an embedded file with an ETag derived from its content. "no-cache" makes
// browsers revalidate every time, so an unchanged file costs an empty 304 and a file changed by
// a deploy is never served stale. Hashes are remembered because a.static is fixed for the
// life of the process.
func (a *App) serveStatic(w http.ResponseWriter, r *http.Request, name, ctype string, b []byte) {
	tag, ok := a.etags.Load(name)
	if !ok {
		sum := sha256.Sum256(b)
		tag, _ = a.etags.LoadOrStore(name, `"`+hex.EncodeToString(sum[:16])+`"`)
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", tag.(string))
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(b)) // answers If-None-Match with 304
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := 0
	for i := range s {
		if i > maxBytes {
			break
		}
		n = i
	}
	return s[:n]
}

func (a *App) staticFile(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/static/")
	if name == "" || !fs.ValidPath(name) {
		http.NotFound(w, r)
		return
	}
	b, err := fs.ReadFile(a.static, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ct := mime.TypeByExtension(path.Ext(name))
	if ct == "" {
		ct = "application/octet-stream"
	}
	a.serveStatic(w, r, name, ct, b)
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
	tr, err := a.db.trending(8)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	rc, err := a.db.recent(8)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	topics, err := a.db.recentTopics(8)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	topicFiles := map[string][]string{}
	for _, t := range topics {
		topicFiles[t.ID] = a.db.fileIDsIn(t.ID, 100)
	}
	files, folders := a.db.totals()
	writeJSON(w, 200, map[string]any{
		"trending": tr, "recent": rc, "topics": topics, "topic_files": topicFiles, "counts": a.db.materialCounts(),
		"labels": typeLabels(), "files": files, "folders": folders,
	})
}

func (a *App) search(w http.ResponseWriter, r *http.Request) {
	q := truncateUTF8(r.URL.Query().Get("q"), 100)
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
	// saved lists may still hold the ID a file had before it was copied to Drive
	asked := map[string]string{}
	for i, id := range ids {
		if to := a.db.resolveID(id); to != id {
			asked[to], ids[i] = id, to
		}
	}
	items, err := a.db.byIDs(ids)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	for i := range items {
		if old, ok := asked[items[i].ID]; ok {
			items[i].ID = old
		}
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
	writeJSON(w, 200, map[string]any{"node": n, "crumbs": a.db.breadcrumbs(n.ParentID), "labels": typeLabels()})
}

func (a *App) countView(w http.ResponseWriter, r *http.Request) {
	if id := r.PathValue("id"); idRe.MatchString(id) {
		a.db.bump(a.db.resolveID(id), "views")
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
	var path string
	if strings.HasPrefix(n.ID, uploadPrefix) {
		path = a.uploadPath(n.ID)
	} else {
		path, err = a.cache.Path(r.Context(), n)
	}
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
	fi, err := f.Stat()
	if err != nil {
		http.Error(w, "unavailable", http.StatusBadGateway)
		return
	}
	name := strings.NewReplacer("/", "_", "\\", "_").Replace(n.Name)
	if !strings.HasSuffix(strings.ToLower(name), ".pdf") {
		name += ".pdf"
	}
	disp := "inline"
	if download {
		disp = "attachment"
		if r.Method == http.MethodGet && r.Header.Get("Range") == "" {
			a.db.bump(id, "downloads")
		}
	}
	w.Header().Set("Content-Type", "application/pdf")
	if cd := mime.FormatMediaType(disp, map[string]string{"filename": name}); cd != "" {
		w.Header().Set("Content-Disposition", cd)
	}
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
	if a.cfg.AdminToken == "" {
		return false
	}
	tok := r.Header.Get("X-Admin-Token")
	if tok == "" {
		tok, _ = strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	if tok == "" {
		return false
	}
	x, y := sha256.Sum256([]byte(tok)), sha256.Sum256([]byte(a.cfg.AdminToken))
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

func (a *App) adminOK(w http.ResponseWriter, r *http.Request) bool {
	if a.adminAuth(r) {
		return true
	}
	if u := a.staffSession(r); u != nil {
		if r.Method != http.MethodGet && !sameOrigin(r) {
			jerr(w, 403, "cross-site request blocked")
			return false
		}
		return true
	}
	if a.limits != nil {
		if ok, _, reset := a.limits.allow("admin-fail:" + a.clientIP(r)); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(max(int(time.Until(reset).Seconds())+1, 1)))
			jerr(w, 429, "too many attempts, slow down")
			return false
		}
	}
	time.Sleep(500 * time.Millisecond) // slow down guessing
	jerr(w, 401, "please sign in as admin")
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
		"drive_configured": a.syncer.hasSource(), "demo": a.cfg.Demo})
}

func fsReadFile(f fs.FS, name string) ([]byte, error) { return fs.ReadFile(f, name) }

func clip(s string) string { return truncateUTF8(strings.TrimSpace(s), 80) }

// filterOpts reads the shared filter query parameters (q, type, class, subject, date).
func filterOpts(r *http.Request) ListOpts {
	q := r.URL.Query()
	year, _ := parseYear(q.Get("year"))
	level, _ := parseDifficulty(q.Get("difficulty"))
	return ListOpts{Year: year, Difficulty: level, Author: clip(q.Get("author")), Q: truncateUTF8(q.Get("q"), 100), Type: validType(q.Get("type")),
		Class: clip(q.Get("class")), Subject: clip(q.Get("subject")), Since: dateSince(q.Get("date"))}
}

// explore powers the home page: filtered, paged files plus dropdown options with counts.
func (a *App) explore(w http.ResponseWriter, r *http.Request) {
	o := filterOpts(r)
	o.Sort = "new"
	if sv := r.URL.Query().Get("sort"); sv == "name" || sv == "popular" || sv == "new" {
		o.Sort = sv
	}
	o.Limit = intParam(r, "limit", 24, 1, 60)
	o.Offset = intParam(r, "offset", 0, 0, 1000000)
	items, total, err := a.db.listFiles(o)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	resp := map[string]any{"items": items, "total": total, "offset": o.Offset}
	if o.Offset == 0 {
		resp["facets"] = a.db.facets(o)
	}
	writeJSON(w, 200, resp)
}
