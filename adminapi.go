package main

// Endpoints behind the admin panel: the Home overview, the file library and the upload preview.

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

const libraryPage = 50

// The two "needs attention" conditions, shared by the Home counts and the library filter.
const (
	sqlUnassigned = `(n.class_name='' OR n.class_name='` + unsortedClass + `' OR n.subject='')`
	sqlNoYear     = `n.material='papers' AND COALESCE((SELECT y.year FROM file_meta y WHERE y.file_id=n.id),0)=0`
)

// adminLibrary lists one page of files. Filters: q (name or author), class, subject, type, year,
// filter=unassigned|noyear and offset.
func (a *App) adminLibrary(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	q := r.URL.Query()
	where, args := []string{"n.is_folder=0"}, []any{}
	add := func(cond string, v ...any) { where, args = append(where, cond), append(args, v...) }
	if t := strings.TrimSpace(q.Get("q")); t != "" {
		p := "%" + likeEscape(truncateUTF8(t, 80)) + "%"
		add(`(n.name LIKE ? ESCAPE '\' OR m.author LIKE ? ESCAPE '\')`, p, p)
	}
	if v := q.Get("class"); v != "" {
		add("n.class_name=?", v)
	}
	if v := q.Get("subject"); v != "" {
		add("n.subject=?", v)
	}
	if v := q.Get("type"); v != "" {
		add("n.material=?", v)
	}
	if v, err := strconv.Atoi(q.Get("year")); err == nil && v > 0 {
		add("m.year=?", v)
	}
	switch q.Get("filter") {
	case "unassigned":
		add(sqlUnassigned)
	case "noyear":
		add(sqlNoYear)
	}
	off, _ := strconv.Atoi(q.Get("offset"))
	off = max(off, 0)
	from := ` FROM nodes n LEFT JOIN file_meta m ON m.file_id=n.id WHERE ` + strings.Join(where, " AND ")
	var total int
	if err := a.db.QueryRow(`SELECT COUNT(*)`+from, args...).Scan(&total); err != nil {
		jerr(w, 500, "database error")
		return
	}
	rows, err := a.db.Query(`SELECT n.id,n.name,n.material,n.class_name,n.subject,n.size,n.modified,n.views,n.downloads,
 EXISTS(SELECT 1 FROM overrides o WHERE o.file_id=n.id),COALESCE(m.year,0),COALESCE(m.difficulty,''),COALESCE(m.author,'')`+
		from+` ORDER BY n.modified DESC,n.name,n.id LIMIT ? OFFSET ?`, append(args, libraryPage, off)...)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name, mat, cls, sub, mod, diff, author string
		var size int64
		var views, downloads, year int
		var manual bool
		if rows.Scan(&id, &name, &mat, &cls, &sub, &size, &mod, &views, &downloads, &manual, &year, &diff, &author) == nil {
			out = append(out, map[string]any{"id": id, "name": name, "type": mat, "class": cls, "subject": sub, "size": size,
				"modified": mod, "views": views, "downloads": downloads, "upload": strings.HasPrefix(id, uploadPrefix), "manual": manual,
				"year": year, "difficulty": diff, "author": author})
		}
	}
	writeJSON(w, 200, map[string]any{"items": out, "total": total, "offset": off, "limit": libraryPage})
}

// adminDeleteFile removes any file, including ones synced from Drive (the Drive copy is trashed).
func (a *App) adminDeleteFile(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		jerr(w, 400, "bad id")
		return
	}
	if n, err := a.db.getNode(id); err != nil || n.IsFolder {
		jerr(w, 404, "file not found")
		return
	}
	a.removeFile(w, r, id)
}

// adminOverview is everything the Home section shows, in one request.
func (a *App) adminOverview(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	count := func(q string, args ...any) (n int) {
		a.db.QueryRow(q, args...).Scan(&n)
		return
	}
	var last any
	if h := a.db.syncHistory(1); len(h) > 0 {
		last = h[0]
	}
	writeJSON(w, 200, map[string]any{
		"files":      count(`SELECT COUNT(*) FROM nodes n WHERE n.is_folder=0`),
		"unassigned": count(`SELECT COUNT(*) FROM nodes n WHERE n.is_folder=0 AND ` + sqlUnassigned),
		"noyear":     count(`SELECT COUNT(*) FROM nodes n WHERE n.is_folder=0 AND ` + sqlNoYear),
		"students":   count(`SELECT COUNT(*) FROM users WHERE role='student'`),
		"notices":    count(`SELECT COUNT(*) FROM notices WHERE expires='' OR expires>?`, time.Now().UTC().Format(time.RFC3339)),
		"last_sync":  last, "syncing": a.syncer.Running(), "drive_configured": a.syncer.hasSource(), "demo": a.cfg.Demo,
	})
}

// filing is where an uploaded file goes.
type filing struct {
	Class, Subject, Type, Chapter string
	Year                          int
}

// planFiling fills whatever the admin left blank from the file name (see autoclass.go).
// The upload and its preview both use it, so the preview shows what will really happen.
func planFiling(filename, title string, p filing) filing {
	class, subject, typ := detectNotes(filename, title)
	if p.Class == "" {
		p.Class = normClass(class)
	}
	if p.Subject == "" {
		p.Subject = normSubject(subject)
	}
	if p.Chapter == "" {
		p.Chapter = detectChapter(filename, title)
	}
	if p.Type == "" {
		p.Type = typ
	}
	if p.Type == "" {
		p.Type = "notes"
	}
	if p.Class == "" {
		p.Class = unsortedClass
	}
	if p.Subject == "" {
		p.Subject = unsortedSubject
	}
	if p.Type == "papers" && p.Year == 0 {
		p.Year = yearInName(filename + " " + title)
	}
	return p
}

// adminUploadPreview says how files with these names would be filed. Nothing is stored.
func (a *App) adminUploadPreview(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	var in struct {
		Names                                      []string
		Class, Subject, Type, Chapter, Title, Year string
	}
	if !readJSON(w, r, &in, 16<<10) {
		return
	}
	if len(in.Names) == 0 || len(in.Names) > 20 {
		jerr(w, 400, "choose 1–20 PDF files")
		return
	}
	year, err := parseYear(in.Year)
	if err != nil {
		jerr(w, 400, err.Error())
		return
	}
	title := cleanText(in.Title, 120)
	if len(in.Names) > 1 {
		title = ""
	}
	given := filing{normClass(in.Class), normSubject(in.Subject), validType(in.Type), normChapter(in.Chapter), year}
	out := []map[string]any{}
	for _, name := range in.Names {
		p := planFiling(name, title, given)
		out = append(out, map[string]any{"name": name, "class": p.Class, "subject": p.Subject, "type": p.Type, "chapter": p.Chapter,
			"year": p.Year, "year_in_name": yearInName(name + " " + title)})
	}
	writeJSON(w, 200, map[string]any{"items": out})
}
