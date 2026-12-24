package main

// GET /api/v1/export: the whole library as one JSON document (a "soft database"),
// with the same filters as /api/v1/files and no paging.

import (
	"net/http"
	"strconv"
)

func (a *App) v1Export(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	// A mistyped filter must not quietly return the whole library: callers may act on the list.
	year, err := parseYear(q.Get("year"))
	if err != nil {
		apiErr(w, 400, "bad_request", err.Error())
		return
	}
	if _, err := parseDifficulty(q.Get("difficulty")); err != nil {
		apiErr(w, 400, "bad_request", err.Error())
		return
	}
	if t := q.Get("type"); t != "" && validType(t) == "" {
		apiErr(w, 400, "bad_request", "unknown type, see /api/v1/material-types")
		return
	}
	folder := q.Get("folder")
	if folder != "" && !idRe.MatchString(folder) {
		apiErr(w, 400, "bad_request", "invalid folder id")
		return
	}
	if d := q.Get("date"); d != "" && dateSince(d) == "" {
		apiErr(w, 400, "bad_request", "date must be week, month, 3months or year")
		return
	}
	o := filterOpts(r)
	o.Folder, o.Sort, o.Limit = folder, validSort(q.Get("sort")), -1 // SQLite: no limit
	items, total, err := a.db.listFiles(o)
	if err != nil {
		apiErr(w, 500, "internal", "database error")
		return
	}
	filters := map[string]string{}
	for _, k := range []string{"q", "class", "subject", "type", "year", "difficulty", "author", "date", "folder"} {
		if v := q.Get(k); v != "" {
			filters[k] = v
		}
	}
	// counts of the returned files; files without a value are counted under ""
	counts := map[string]map[string]int{"class": {}, "subject": {}, "type": {}, "year": {}, "difficulty": {}, "author": {}}
	for _, n := range items {
		y := ""
		if n.Year != 0 {
			y = strconv.Itoa(n.Year)
		}
		for k, v := range map[string]string{"class": n.Class, "subject": n.Subject, "type": n.Material, "year": y, "difficulty": n.Difficulty, "author": n.Author} {
			counts[k][v]++
		}
	}
	if year != 0 {
		filters["year"] = strconv.Itoa(year)
	}
	if q.Get("download") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="library.json"`)
	}
	writeJSON(w, 200, map[string]any{"data": a.toItems(r, items),
		"meta": map[string]any{"total": total, "generated_at": now(), "filters": filters, "counts": counts}})
}
