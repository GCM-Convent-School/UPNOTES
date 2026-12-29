package main

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Note types ("Class Notes", "Past Papers", ...). The four built-in ones can be renamed and
// admins can add their own (e.g. "Chapterwise Notes") under Classes and types. They live in the
// database table note_types and are kept in memory here.

type NoteType struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Builtin bool   `json:"builtin"`
}

var builtinTypes = []NoteType{
	{"notes", "Class Notes", true},
	{"papers", "Past Papers", true},
	{"revision", "Revision Summaries", true},
	{"worksheets", "Worksheets", true},
	{"qbank", "Question Bank", true},
}

const (
	maxTypes        = 20
	typeLabelMax    = 40
	typeLabelMin    = 3
	customKeyPrefix = "c-"
)

var typeReg struct {
	sync.RWMutex
	list []NoteType
}

func init() { typeReg.list = append([]NoteType(nil), builtinTypes...) }

func typeList() []NoteType {
	typeReg.RLock()
	defer typeReg.RUnlock()
	return append([]NoteType(nil), typeReg.list...)
}

func typeLabel(key string) string {
	typeReg.RLock()
	defer typeReg.RUnlock()
	for _, t := range typeReg.list {
		if t.Key == key {
			return t.Label
		}
	}
	return ""
}

func typeLabels() map[string]string {
	out := map[string]string{}
	for _, t := range typeList() {
		out[t.Key] = t.Label
	}
	return out
}

// loadTypes rebuilds the in-memory list from the database.
func (d *DB) loadTypes() {
	labels := map[string]string{}
	var custom []NoteType
	if rows, err := d.Query(`SELECT key,label FROM note_types ORDER BY pos,key`); err == nil {
		for rows.Next() {
			var k, l string
			if rows.Scan(&k, &l) == nil {
				labels[k] = l
			}
		}
		rows.Close()
	}
	list := make([]NoteType, 0, len(builtinTypes)+len(labels))
	for _, b := range builtinTypes {
		if l := labels[b.Key]; l != "" {
			b.Label = l
		}
		delete(labels, b.Key)
		list = append(list, b)
	}
	if rows, err := d.Query(`SELECT key,label FROM note_types ORDER BY pos,key`); err == nil {
		for rows.Next() {
			var k, l string
			if rows.Scan(&k, &l) == nil && strings.HasPrefix(k, customKeyPrefix) {
				custom = append(custom, NoteType{Key: k, Label: l})
			}
		}
		rows.Close()
	}
	typeReg.Lock()
	typeReg.list = append(list, custom...)
	typeReg.Unlock()
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func cleanTypeLabel(s string) string {
	s = strings.NewReplacer("/", "-", "\\", "-").Replace(cleanText(s, typeLabelMax*2))
	s = strings.Join(strings.Fields(s), " ")
	return s
}

func typeLabelTaken(label, exceptKey string) bool {
	for _, t := range typeList() {
		if t.Key != exceptKey && strings.EqualFold(t.Label, label) {
			return true
		}
	}
	return false
}

func checkTypeLabel(label, exceptKey string) string {
	switch n := utf8.RuneCountInString(label); {
	case n < typeLabelMin:
		return "the name needs at least 3 characters"
	case n > typeLabelMax:
		return "the name can have at most 40 characters"
	}
	if typeLabelTaken(label, exceptKey) {
		return "there is already a type with that name"
	}
	return ""
}

// publicTypes lets the student portal and the admin panel load the current list.
func (a *App) publicTypes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	writeJSON(w, 200, map[string]any{"types": typeList()})
}

func (a *App) adminAddType(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	var in struct{ Label string }
	if !readJSON(w, r, &in, 1024) {
		return
	}
	label := cleanTypeLabel(in.Label)
	if msg := checkTypeLabel(label, ""); msg != "" {
		jerr(w, 400, msg)
		return
	}
	if len(typeList()) >= maxTypes {
		jerr(w, 400, "too many types (maximum 20)")
		return
	}
	base := customKeyPrefix + strings.Trim(slugRe.ReplaceAllString(strings.ToLower(label), "-"), "-")
	if base == customKeyPrefix {
		base += "type"
	}
	key := base
	for i := 2; typeLabel(key) != ""; i++ {
		key = base + "-" + strconv.Itoa(i)
	}
	var pos int
	a.db.QueryRow(`SELECT COALESCE(MAX(pos),0)+1 FROM note_types`).Scan(&pos)
	if _, err := a.db.Exec(`INSERT INTO note_types(key,label,pos) VALUES(?,?,?)`, key, label, pos); err != nil {
		jerr(w, 500, "could not save")
		return
	}
	a.db.loadTypes()
	writeJSON(w, 201, map[string]any{"types": typeList(), "key": key})
}

func (a *App) adminRenameType(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	key := r.PathValue("key")
	if typeLabel(key) == "" {
		jerr(w, 404, "unknown type")
		return
	}
	var in struct{ Label string }
	if !readJSON(w, r, &in, 1024) {
		return
	}
	label := cleanTypeLabel(in.Label)
	if msg := checkTypeLabel(label, key); msg != "" {
		jerr(w, 400, msg)
		return
	}
	if _, err := a.db.Exec(`INSERT INTO note_types(key,label,pos) VALUES(?,?,0) ON CONFLICT(key) DO UPDATE SET label=excluded.label`, key, label); err != nil {
		jerr(w, 500, "could not save")
		return
	}
	a.db.loadTypes()
	writeJSON(w, 200, map[string]any{"types": typeList()})
}

// adminDeleteType removes a custom type; its files go back to "Class Notes". Built-in types stay.
func (a *App) adminDeleteType(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	key := r.PathValue("key")
	if !strings.HasPrefix(key, customKeyPrefix) || typeLabel(key) == "" {
		jerr(w, 400, "only types you added can be deleted (the built-in ones can be renamed)")
		return
	}
	a.db.Exec(`UPDATE nodes SET material='notes' WHERE material=?`, key)
	a.db.Exec(`UPDATE overrides SET material='notes' WHERE material=?`, key)
	a.db.Exec(`DELETE FROM note_types WHERE key=?`, key)
	a.db.loadTypes()
	writeJSON(w, 200, map[string]any{"types": typeList()})
}
