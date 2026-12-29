package main

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver (no CGO)
)

type Node struct {
	ID        string `json:"id"`
	ParentID  string `json:"parent_id"`
	Name      string `json:"name"`
	IsFolder  bool   `json:"is_folder"`
	Size      int64  `json:"size"`
	Modified  string `json:"modified"`
	Material  string `json:"material"`
	Path      string `json:"path"`
	Class     string `json:"class"`
	Subject   string `json:"subject"`
	Views     int    `json:"views"`
	Downloads int    `json:"downloads"`
	Children  int    `json:"children"`

	Year       int    `json:"year"`
	Difficulty string `json:"difficulty"`
	Author     string `json:"author"`
}

type Crumb struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type SyncLog struct {
	Started  string `json:"started"`
	Finished string `json:"finished"`
	Status   string `json:"status"`
	Message  string `json:"message"`
	Files    int    `json:"files"`
	Folders  int    `json:"folders"`
	Trigger  string `json:"trigger"`
}

type DB struct{ *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS nodes(
  id TEXT PRIMARY KEY,
  parent_id TEXT NOT NULL DEFAULT 'root',
  name TEXT NOT NULL,
  is_folder INTEGER NOT NULL,
  size INTEGER NOT NULL DEFAULT 0,
  modified TEXT NOT NULL DEFAULT '',
  material TEXT NOT NULL DEFAULT '',
  path TEXT NOT NULL DEFAULT '',
  class_name TEXT NOT NULL DEFAULT '',
  subject TEXT NOT NULL DEFAULT '',
  views INTEGER NOT NULL DEFAULT 0,
  downloads INTEGER NOT NULL DEFAULT 0,
  seen INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_nodes_parent ON nodes(parent_id);
CREATE TABLE IF NOT EXISTS sync_log(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  started TEXT, finished TEXT, status TEXT, message TEXT,
  files INTEGER DEFAULT 0, folders INTEGER DEFAULT 0, trigger TEXT
);`

func openDB(path string) (*DB, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	d, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(4)
	if _, err := d.Exec(schema + accountsSchema + tokensSchema + metaSchema); err != nil {
		d.Close()
		return nil, err
	}
	db := &DB{d}
	if err := db.migrate(); err != nil || db.migrateAccounts() != nil {
		d.Close()
		return nil, err
	}
	db.loadTypes()
	if err := db.fillPaperYears(); err != nil {
		d.Close()
		return nil, err
	}
	return db, nil
}

const nodeCols = `n.id,n.parent_id,n.name,n.is_folder,n.size,n.modified,n.material,n.path,n.class_name,n.subject,n.views,n.downloads,
 (SELECT COUNT(*) FROM nodes c WHERE c.parent_id=n.id),
 COALESCE((SELECT m.year FROM file_meta m WHERE m.file_id=n.id),0),
 COALESCE((SELECT m.difficulty FROM file_meta m WHERE m.file_id=n.id),''),
 COALESCE((SELECT m.author FROM file_meta m WHERE m.file_id=n.id),'')`

type scanner interface{ Scan(...any) error }

func scanNode(r scanner) (Node, error) {
	var n Node
	var f int
	err := r.Scan(&n.ID, &n.ParentID, &n.Name, &f, &n.Size, &n.Modified, &n.Material, &n.Path, &n.Class, &n.Subject, &n.Views, &n.Downloads, &n.Children,
		&n.Year, &n.Difficulty, &n.Author)
	n.IsFolder = f == 1
	return n, err
}

func (d *DB) queryNodes(q string, args ...any) ([]Node, error) {
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Node{}
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (d *DB) getNode(id string) (Node, error) {
	if id == "root" {
		var c int
		d.QueryRow(`SELECT COUNT(*) FROM nodes WHERE parent_id='root'`).Scan(&c)
		return Node{ID: "root", Name: "Home", IsFolder: true, Children: c}, nil
	}
	return scanNode(d.QueryRow(`SELECT `+nodeCols+` FROM nodes n WHERE n.id=?`, d.resolveID(id)))
}

func (d *DB) breadcrumbs(id string) []Crumb {
	crumbs := []Crumb{}
	for i := 0; i < 30 && id != "root" && id != ""; i++ {
		var name, parent string
		if err := d.QueryRow(`SELECT name,parent_id FROM nodes WHERE id=?`, id).Scan(&name, &parent); err != nil {
			break
		}
		crumbs = append([]Crumb{{ID: id, Name: name}}, crumbs...)
		id = parent
	}
	return append([]Crumb{{ID: "root", Name: "Home"}}, crumbs...)
}

func (d *DB) browse(id, typ, sortBy string) ([]Node, error) {
	items, err := d.queryNodes(`SELECT `+nodeCols+` FROM nodes n WHERE n.parent_id=?`, id)
	if err != nil {
		return nil, err
	}
	out := items[:0]
	for _, n := range items {
		if !n.IsFolder && typ != "" && n.Material != typ {
			continue
		}
		out = append(out, n)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.IsFolder != b.IsFolder {
			return a.IsFolder
		}
		if !a.IsFolder {
			switch sortBy {
			case "new":
				if a.Modified != b.Modified {
					return a.Modified > b.Modified
				}
			case "popular":
				sa, sb := a.Views+2*a.Downloads, b.Views+2*b.Downloads
				if sa != sb {
					return sa > sb
				}
			}
		}
		return naturalLess(a.Name, b.Name)
	})
	return out, nil
}

func likeEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func (d *DB) search(q, typ string, limit int) ([]Node, error) {
	terms := strings.Fields(strings.ToLower(q))
	if len(terms) == 0 && typ == "" {
		return []Node{}, nil
	}
	if len(terms) > 8 {
		terms = terms[:8]
	}
	where := []string{}
	args := []any{}
	for _, t := range terms {
		where = append(where, `(lower(n.name) LIKE ? ESCAPE '\' OR lower(n.path) LIKE ? ESCAPE '\')`)
		p := "%" + likeEscape(t) + "%"
		args = append(args, p, p)
	}
	cond := "1=1"
	if len(where) > 0 {
		cond = strings.Join(where, " AND ")
	}
	if typ != "" {
		cond += ` AND n.is_folder=0 AND n.material=?`
		args = append(args, typ)
	}
	args = append(args, limit)
	return d.queryNodes(`SELECT `+nodeCols+` FROM nodes n WHERE `+cond+
		` ORDER BY n.is_folder DESC,(n.views+2*n.downloads) DESC,n.name COLLATE NOCASE LIMIT ?`, args...)
}

func (d *DB) trending(limit int) ([]Node, error) {
	return d.queryNodes(`SELECT `+nodeCols+` FROM nodes n WHERE n.is_folder=0 AND (n.views+n.downloads)>0
 ORDER BY (n.views+2*n.downloads) DESC,n.name LIMIT ?`, limit)
}

func (d *DB) recent(limit int) ([]Node, error) {
	return d.queryNodes(`SELECT `+nodeCols+` FROM nodes n WHERE n.is_folder=0 ORDER BY n.modified DESC,n.name LIMIT ?`, limit)
}

// recentTopics returns folders (chapters/topics) ordered by their newest file.
func (d *DB) recentTopics(limit int) ([]Node, error) {
	return d.queryNodes(`SELECT `+nodeCols+` FROM nodes n
 JOIN (SELECT parent_id,MAX(modified) m FROM nodes WHERE is_folder=0 GROUP BY parent_id) x ON x.parent_id=n.id
 WHERE n.is_folder=1 ORDER BY x.m DESC,n.name LIMIT ?`, limit)
}

// fileIDsIn lists the ids of files directly inside a folder (used for reading progress).
func (d *DB) fileIDsIn(folder string, limit int) []string {
	out := []string{}
	rows, err := d.Query(`SELECT id FROM nodes WHERE parent_id=? AND is_folder=0 LIMIT ?`, folder, limit)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

func (d *DB) byIDs(ids []string) ([]Node, error) {
	if len(ids) == 0 {
		return []Node{}, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return d.queryNodes(`SELECT `+nodeCols+` FROM nodes n WHERE n.id IN (`+ph+`)`, args...)
}

func (d *DB) materialCounts() map[string]int {
	out := map[string]int{}
	rows, err := d.Query(`SELECT material,COUNT(*) FROM nodes WHERE is_folder=0 GROUP BY material`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var m string
		var c int
		rows.Scan(&m, &c)
		out[m] = c
	}
	return out
}

func (d *DB) totals() (files, folders int) {
	d.QueryRow(`SELECT COUNT(*) FROM nodes WHERE is_folder=0`).Scan(&files)
	d.QueryRow(`SELECT COUNT(*) FROM nodes WHERE is_folder=1`).Scan(&folders)
	return
}

func (d *DB) bump(id, col string) {
	if col != "views" && col != "downloads" {
		return
	}
	d.Exec(`UPDATE nodes SET `+col+`=`+col+`+1 WHERE id=? AND is_folder=0`, id)
}

// applySync replaces the stored tree in one transaction, keeping view/download counters.
func (d *DB) applySync(items []Node) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE nodes SET seen=0 WHERE substr(id,1,4)<>'upl_'`); err != nil {
		return err
	}
	st, err := tx.Prepare(`INSERT INTO nodes(id,parent_id,name,is_folder,size,modified,material,path,class_name,subject,seen)
 VALUES(?,?,?,?,?,?,?,?,?,?,1)
 ON CONFLICT(id) DO UPDATE SET parent_id=excluded.parent_id,name=excluded.name,is_folder=excluded.is_folder,
 size=excluded.size,modified=excluded.modified,material=excluded.material,path=excluded.path,
 class_name=excluded.class_name,subject=excluded.subject,seen=1`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, n := range items {
		// Someone moved this file to another folder in Drive: Drive now decides its class, subject
		// and type, replacing what was chosen in the portal earlier.
		if _, err := tx.Exec(`UPDATE overrides SET class_name=?,subject=?,material='' WHERE file_id=? AND
 EXISTS(SELECT 1 FROM nodes WHERE id=? AND parent_id<>? AND parent_id<>'')`, n.Class, n.Subject, n.ID, n.ID, n.ParentID); err != nil {
			return err
		}
		f := 0
		if n.IsFolder {
			f = 1
		}
		if _, err := st.Exec(n.ID, n.ParentID, n.Name, f, n.Size, n.Modified, n.Material, n.Path, n.Class, n.Subject); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM nodes WHERE seen=0 AND substr(id,1,4)<>'upl_'`); err != nil {
		return err
	}
	// admin-assigned class/subject/type win over what was detected from the folder names
	if _, err := tx.Exec(`UPDATE nodes SET
 class_name=COALESCE((SELECT o.class_name FROM overrides o WHERE o.file_id=nodes.id),class_name),
 subject=COALESCE((SELECT o.subject FROM overrides o WHERE o.file_id=nodes.id),subject),
 material=COALESCE((SELECT NULLIF(o.material,'') FROM overrides o WHERE o.file_id=nodes.id),material),
 name=COALESCE((SELECT NULLIF(o.name,'') FROM overrides o WHERE o.file_id=nodes.id),name)
 WHERE id IN (SELECT file_id FROM overrides)`); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return d.fillPaperYears()
}

func (d *DB) allFileIDs() (map[string]bool, error) {
	out := map[string]bool{}
	rows, err := d.Query(`SELECT id FROM nodes WHERE is_folder=0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (d *DB) logSync(l SyncLog) {
	d.Exec(`INSERT INTO sync_log(started,finished,status,message,files,folders,trigger) VALUES(?,?,?,?,?,?,?)`,
		l.Started, l.Finished, l.Status, l.Message, l.Files, l.Folders, l.Trigger)
	d.Exec(`DELETE FROM sync_log WHERE id NOT IN (SELECT id FROM sync_log ORDER BY id DESC LIMIT 50)`)
}

func (d *DB) syncHistory(limit int) []SyncLog {
	out := []SyncLog{}
	rows, err := d.Query(`SELECT started,finished,status,message,files,folders,trigger FROM sync_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var l SyncLog
		rows.Scan(&l.Started, &l.Finished, &l.Status, &l.Message, &l.Files, &l.Folders, &l.Trigger)
		out = append(out, l)
	}
	return out
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

type ListOpts struct {
	Q, Type, Folder, Class, Subject, Since, Sort string
	Difficulty, Author                           string
	Year                                         int
	Limit, Offset                                int
}

type Facet struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type Facets struct {
	Classes  []Facet `json:"classes"`
	Subjects []Facet `json:"subjects"`
	Types    []Facet `json:"types"`
	Dates    []Facet `json:"dates"`

	Years        []Facet `json:"years"`
	Difficulties []Facet `json:"difficulties"`
	Authors      []Facet `json:"authors"`
}

var dateBuckets = []struct {
	Key  string
	Days int
}{{"week", 7}, {"month", 30}, {"3months", 90}, {"year", 365}}

// dateSince converts a bucket key into an RFC3339 cutoff ("" if unknown).
func dateSince(key string) string {
	for _, b := range dateBuckets {
		if b.Key == key {
			return time.Now().UTC().AddDate(0, 0, -b.Days).Format(time.RFC3339)
		}
	}
	return ""
}

// whereFor builds the file filter; dimensions named in skip are left out (used for facet counts).
func whereFor(o ListOpts, skip ...string) (string, []any) {
	skipped := map[string]bool{}
	for _, s := range skip {
		skipped[s] = true
	}
	cond := []string{"n.is_folder=0"}
	args := []any{}
	terms := strings.Fields(strings.ToLower(o.Q))
	if len(terms) > 8 {
		terms = terms[:8]
	}
	for _, t := range terms {
		cond = append(cond, `(lower(n.name) LIKE ? ESCAPE '\' OR lower(n.path) LIKE ? ESCAPE '\' OR EXISTS(SELECT 1 FROM file_meta m WHERE m.file_id=n.id AND lower(m.author) LIKE ? ESCAPE '\'))`)
		p := "%" + likeEscape(t) + "%"
		args = append(args, p, p, p)
	}
	meta := func(skip, col string, v any) {
		if !skipped[skip] {
			cond = append(cond, "EXISTS(SELECT 1 FROM file_meta m WHERE m.file_id=n.id AND m."+col+"=?)")
			args = append(args, v)
		}
	}
	if o.Year != 0 {
		meta("year", "year", o.Year)
	}
	if o.Difficulty != "" {
		meta("difficulty", "difficulty", o.Difficulty)
	}
	if o.Author != "" {
		meta("author", "author", o.Author)
	}
	if o.Type != "" && !skipped["type"] {
		cond = append(cond, "n.material=?")
		args = append(args, o.Type)
	}
	if o.Folder != "" {
		cond = append(cond, "n.parent_id=?")
		args = append(args, o.Folder)
	}
	if o.Class != "" && !skipped["class"] {
		cond = append(cond, "n.class_name=?")
		args = append(args, o.Class)
	}
	if o.Subject != "" && !skipped["subject"] {
		cond = append(cond, "n.subject=?")
		args = append(args, o.Subject)
	}
	if o.Since != "" && !skipped["date"] {
		cond = append(cond, "n.modified>=?")
		args = append(args, o.Since)
	}
	return strings.Join(cond, " AND "), args
}

// listFiles returns a page of files matching the filters, plus the total match count.
func (d *DB) listFiles(o ListOpts) ([]Node, int, error) {
	where, args := whereFor(o)
	var total int
	if err := d.QueryRow(`SELECT COUNT(*) FROM nodes n WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := "n.name COLLATE NOCASE"
	switch o.Sort {
	case "new":
		order = "n.modified DESC,n.name COLLATE NOCASE"
	case "popular":
		order = "(n.views+2*n.downloads) DESC,n.name COLLATE NOCASE"
	}
	args = append(args, o.Limit, o.Offset)
	items, err := d.queryNodes(`SELECT `+nodeCols+` FROM nodes n WHERE `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, args...)
	return items, total, err
}

func (d *DB) facetQuery(col string, where string, args []any) []Facet {
	out := []Facet{}
	rows, err := d.Query(`SELECT `+col+`,COUNT(*) FROM nodes n WHERE `+where+` AND `+col+`<>'' GROUP BY `+col, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var f Facet
		if rows.Scan(&f.Name, &f.Count) == nil {
			out = append(out, f)
		}
	}
	return out
}

// facets returns option lists with counts; each list ignores its own filter so users can switch freely.
func (d *DB) facets(o ListOpts) Facets {
	var f Facets
	w, a := whereFor(o, "class", "subject")
	f.Classes = d.facetQuery("n.class_name", w, a)
	w, a = whereFor(o, "subject")
	f.Subjects = d.facetQuery("n.subject", w, a)
	sort.Slice(f.Classes, func(i, j int) bool { return naturalLess(f.Classes[i].Name, f.Classes[j].Name) })
	sort.Slice(f.Subjects, func(i, j int) bool { return naturalLess(f.Subjects[i].Name, f.Subjects[j].Name) })
	w, a = whereFor(o, "type")
	f.Types = []Facet{}
	have := map[string]int{}
	for _, t := range d.facetQuery("n.material", w, a) {
		have[t.Name] = t.Count
	}
	for _, t := range typeList() {
		f.Types = append(f.Types, Facet{Name: t.Key, Count: have[t.Key]})
	}
	const metaCol = "(SELECT m.%s FROM file_meta m WHERE m.file_id=n.id)"
	w, a = whereFor(o, "year")
	f.Years = d.facetQuery("NULLIF("+fmt.Sprintf(metaCol, "year")+",0)", w, a)
	sort.Slice(f.Years, func(i, j int) bool { return f.Years[i].Name > f.Years[j].Name })
	w, a = whereFor(o, "difficulty")
	level := map[string]int{}
	for _, x := range d.facetQuery(fmt.Sprintf(metaCol, "difficulty"), w, a) {
		level[x.Name] = x.Count
	}
	f.Difficulties = []Facet{}
	for _, k := range difficulties {
		if level[k] > 0 {
			f.Difficulties = append(f.Difficulties, Facet{Name: k, Count: level[k]})
		}
	}
	w, a = whereFor(o, "author")
	f.Authors = d.facetQuery(fmt.Sprintf(metaCol, "author"), w, a)
	sort.Slice(f.Authors, func(i, j int) bool { return naturalLess(f.Authors[i].Name, f.Authors[j].Name) })
	w, a = whereFor(o, "date")
	f.Dates = []Facet{}
	for _, b := range dateBuckets {
		var c int
		args := append(append([]any{}, a...), dateSince(b.Key))
		d.QueryRow(`SELECT COUNT(*) FROM nodes n WHERE `+w+` AND n.modified>=?`, args...).Scan(&c)
		f.Dates = append(f.Dates, Facet{Name: b.Key, Count: c})
	}
	return f
}

// migrate adds columns introduced after the first release and fills them from stored paths.
func (d *DB) migrate() error {
	rows, err := d.Query(`PRAGMA table_info(nodes)`)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for rows.Next() {
		var cid, nn, pk int
		var name, typ string
		var dflt any
		if rows.Scan(&cid, &name, &typ, &nn, &dflt, &pk) == nil {
			have[name] = true
		}
	}
	rows.Close()
	for _, c := range []string{"class_name", "subject"} {
		if !have[c] {
			if _, err := d.Exec(`ALTER TABLE nodes ADD COLUMN ` + c + ` TEXT NOT NULL DEFAULT ''`); err != nil {
				return err
			}
		}
	}
	if have["class_name"] {
		return nil
	}
	type row struct{ id, path string }
	var todo []row
	r2, err := d.Query(`SELECT id,path FROM nodes WHERE path<>''`)
	if err != nil {
		return err
	}
	for r2.Next() {
		var x row
		if r2.Scan(&x.id, &x.path) == nil {
			todo = append(todo, x)
		}
	}
	r2.Close()
	for _, x := range todo {
		c, s := classSubject(strings.Split(x.path, " / "))
		d.Exec(`UPDATE nodes SET class_name=?,subject=? WHERE id=?`, c, s, x.id)
	}
	return nil
}
