package main

import (
	"context"
	"net/http"
	"sort"
	"time"
)

// Classes and subjects that admins add from the portal, before any notes exist for them.
// They show up as suggestions in the upload form and, when Google Drive is connected for
// uploads, the matching Class and Class / Subject folders are created straight away.

// stdSubjects are suggested for every new class; admins can add anything else.
var stdSubjects = []string{"English", "Hindi", "Mathematics", "Science", "Social Science", "Computer Science"}

func (a *App) adminCatalog(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	classes, subjects := map[string]bool{}, map[string]bool{}
	pairs := map[string]map[string]bool{}
	add := func(c, s string) {
		if c != "" {
			classes[c] = true
			if pairs[c] == nil {
				pairs[c] = map[string]bool{}
			}
			if s != "" {
				pairs[c][s] = true
			}
		}
		if s != "" {
			subjects[s] = true
		}
	}
	for _, q := range []string{
		`SELECT class_name,subject FROM catalog`,
		`SELECT DISTINCT class_name,subject FROM nodes WHERE is_folder=0 AND class_name<>''`,
	} {
		if rows, err := a.db.Query(q); err == nil {
			for rows.Next() {
				var c, s string
				if rows.Scan(&c, &s) == nil {
					add(c, s)
				}
			}
			rows.Close()
		}
	}
	for _, s := range stdSubjects {
		subjects[s] = true
	}
	keys := func(m map[string]bool) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		sort.Slice(out, func(i, j int) bool { return naturalLess(out[i], out[j]) })
		return out
	}
	by := map[string][]string{}
	for c, m := range pairs {
		by[c] = keys(m)
	}
	chapters := map[string][]string{} // "Class 10|Science" -> chapters
	if rows, err := a.db.Query(`SELECT class_name,subject,chapter FROM chapters`); err == nil {
		for rows.Next() {
			var c, s, ch string
			if rows.Scan(&c, &s, &ch) == nil {
				chapters[c+"|"+s] = append(chapters[c+"|"+s], ch)
			}
		}
		rows.Close()
		for k := range chapters {
			v := chapters[k]
			sort.Slice(v, func(i, j int) bool { return naturalLess(v[i], v[j]) })
		}
	}
	authors, years := []string{}, []int{} // for the library filters and the author suggestions
	if rows, err := a.db.Query(`SELECT DISTINCT author FROM file_meta WHERE author<>'' AND file_id IN (SELECT id FROM nodes) ORDER BY author COLLATE NOCASE`); err == nil {
		for rows.Next() {
			var s string
			if rows.Scan(&s) == nil {
				authors = append(authors, s)
			}
		}
		rows.Close()
	}
	if rows, err := a.db.Query(`SELECT DISTINCT year FROM file_meta WHERE year>0 AND file_id IN (SELECT id FROM nodes) ORDER BY year DESC`); err == nil {
		for rows.Next() {
			var y int
			if rows.Scan(&y) == nil {
				years = append(years, y)
			}
		}
		rows.Close()
	}
	writeJSON(w, 200, map[string]any{"authors": authors, "years": years, "classes": keys(classes), "subjects": keys(subjects), "by_class": by, "standard": stdSubjects, "chapters": chapters})
}

// adminCatalogAdd adds a class, or a subject under a class (any signed-in admin may).
func (a *App) adminCatalogAdd(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	var in struct{ Class, Subject, Chapter string }
	if !readJSON(w, r, &in, 1024) {
		return
	}
	class, subject, chapter := normClass(in.Class), normSubject(in.Subject), normChapter(in.Chapter)
	if class == "" {
		jerr(w, 400, "enter a class, for example 10 or Class 10")
		return
	}
	if chapter != "" && subject == "" {
		jerr(w, 400, "choose a subject for the chapter")
		return
	}
	if chapter != "" { // chapter folders live under Type (Class Notes, ...), so the Drive folder appears with the first upload
		if _, err := a.db.Exec(`INSERT OR IGNORE INTO chapters(class_name,subject,chapter) VALUES(?,?,?)`, class, subject, chapter); err != nil {
			jerr(w, 500, "could not save")
			return
		}
	}
	if _, err := a.db.Exec(`INSERT OR IGNORE INTO catalog(class_name,subject) VALUES(?,?)`, class, subject); err != nil {
		jerr(w, 500, "could not save")
		return
	}
	inDrive := false
	if a.driveReady() {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		c := a.driveClient()
		cur, err := a.driveFolder(ctx, c, a.db.getSetting("google_folder_id"), class)
		if err == nil && subject != "" {
			_, err = a.driveFolder(ctx, c, cur, subject)
		}
		if err != nil {
			clearFolderCache()
			jerr(w, 502, "saved in the portal, but Google Drive said: "+err.Error())
			return
		}
		inDrive = true
	}
	writeJSON(w, 201, map[string]any{"class": class, "subject": subject, "chapter": chapter, "drive": inDrive})
}
