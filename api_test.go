package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"mime/multipart"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestAPITokensAndWrite(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sub, _ := fs.Sub(staticFS, "static")
	app := &App{cfg: Config{AdminToken: "admintok", UploadDir: dir, RateLimit: 1000}, db: db, static: sub,
		syncer: &Syncer{db: db}, limits: newLimiter(1000), authLimits: newLimiter(10)}
	h := app.routes()

	do := func(method, path, key, ctype, body string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if ctype != "" {
			r.Header.Set("Content-Type", ctype)
		}
		if strings.HasPrefix(path, "/api/admin/") {
			r.Header.Set("X-Admin-Token", key)
		} else if key != "" {
			r.Header.Set("X-API-Key", key)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var m map[string]any
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	want := func(got, exp int, what string) {
		t.Helper()
		if got != exp {
			t.Fatalf("%s: got %d, want %d", what, got, exp)
		}
	}
	js := "application/json"
	mint := func(scope string) (string, string) {
		c, m := do("POST", "/api/admin/tokens", "admintok", js, `{"name":"app","scope":"`+scope+`","days":30}`)
		want(c, 201, "create token")
		return m["token"].(string), strconv.Itoa(int(m["id"].(float64)))
	}

	c, _ := do("GET", "/api/v1/files", "", "", "")
	want(c, 401, "no token")
	read, readID := mint("read")
	write, _ := mint("write")
	c, _ = do("POST", "/api/admin/tokens", write, js, `{"name":"xx","scope":"write"}`)
	want(c, 401, "api token cannot mint tokens")
	c, _ = do("GET", "/api/v1/files", read, "", "")
	want(c, 200, "read token")
	c, _ = do("POST", "/api/v1/notices", read, js, `{"title":"a","body":"b"}`)
	want(c, 403, "read token cannot write")
	c, _ = do("POST", "/api/v1/sync", read, "", "")
	want(c, 403, "read token cannot sync")

	c, m := do("POST", "/api/v1/notices", write, js, `{"title":"Hello","body":"World"}`)
	want(c, 201, "post notice")
	nid := strconv.Itoa(int(m["data"].(map[string]any)["id"].(float64)))
	c, m = do("POST", "/api/v1/notices", write, js, `{}`)
	want(c, 400, "empty notice")
	if m["error"].(map[string]any)["code"] != "bad_request" {
		t.Fatal("error shape", m)
	}
	c, _ = do("POST", "/api/v1/notices/"+nid+"/pin", write, js, `{"pinned":true}`)
	want(c, 204, "pin")
	c, _ = do("DELETE", "/api/v1/notices/"+nid, write, "", "")
	want(c, 204, "delete notice")

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range map[string]string{"class": "10", "subject": "science", "type": "notes"} {
		mw.WriteField(k, v)
	}
	f, _ := mw.CreateFormFile("file", "ch1.pdf")
	f.Write([]byte("%PDF-1.4 test"))
	mw.Close()
	c, m = do("POST", "/api/v1/files", write, mw.FormDataContentType(), buf.String())
	want(c, 201, "upload")
	id := m["data"].(map[string]any)["ids"].([]any)[0].(string)
	c, _ = do("PATCH", "/api/v1/files/"+id, write, js, `{"name":"Renamed"}`)
	want(c, 200, "rename")
	n, _ := db.getNode(id)
	if n.Name != "Renamed.pdf" || n.Class != "Class 10" || n.Subject != "Science" || n.Material != "notes" {
		t.Fatalf("partial update changed other fields: %+v", n)
	}
	// becoming a past paper needs a year; difficulty and author are optional
	c, _ = do("PATCH", "/api/v1/files/"+id, write, js, `{"type":"papers"}`)
	want(c, 400, "paper without year")
	c, _ = do("PATCH", "/api/v1/files/"+id, write, js, `{"type":"papers","year":1800}`)
	want(c, 400, "silly year")
	c, _ = do("PATCH", "/api/v1/files/"+id, write, js, `{"type":"papers","year":2024,"difficulty":"Hard","author":" Mrs.  Sharma "}`)
	want(c, 200, "set details")
	c, _ = do("PATCH", "/api/v1/files/"+id, write, js, `{"name":"Again"}`)
	want(c, 200, "rename keeps details")
	for q, total := range map[string]float64{"year=2024&difficulty=hard&author=Mrs.+Sharma&type=papers": 1, "q=sharma": 1, "year=2023": 0, "difficulty=easy": 0} {
		c, m = do("GET", "/api/v1/files?"+q, write, "", "")
		want(c, 200, q)
		if got := m["meta"].(map[string]any)["total"]; got != total {
			t.Fatalf("%s: total %v, want %v", q, got, total)
		}
	}
	c, m = do("GET", "/api/v1/filters", write, "", "")
	want(c, 200, "filters")
	for _, k := range []string{"years", "difficulties", "authors"} {
		if l := m["data"].(map[string]any)[k].([]any); len(l) != 1 {
			t.Fatalf("%s facet: %v", k, l)
		}
	}
	// a Drive sync must not wipe the details
	if err := db.applySync(nil); err != nil {
		t.Fatal(err)
	}
	if got := db.getMeta(id); got != (Meta{Year: 2024, Difficulty: "hard", Author: "Mrs. Sharma"}) {
		t.Fatalf("details after sync: %+v", got)
	}
	if detectMaterial("Maths Question Bank.pdf", "") != "qbank" || detectMaterial("x.pdf", "Class 10 / Question Bank") != "qbank" {
		t.Fatal("question bank not detected")
	}
	c, _ = do("DELETE", "/api/v1/files/"+id, write, "", "")
	want(c, 204, "delete file")

	c, _ = do("DELETE", "/api/admin/tokens/"+readID, "admintok", "", "")
	want(c, 204, "revoke")
	c, _ = do("GET", "/api/v1/files", read, "", "")
	want(c, 401, "revoked token")

	db.Exec(`UPDATE api_tokens SET expires='2000-01-01T00:00:00Z'`)
	c, _ = do("GET", "/api/v1/files", write, "", "")
	want(c, 401, "expired token")
	db.Exec(`UPDATE api_tokens SET expires='', created_by=999`)
	c, _ = do("GET", "/api/v1/files", write, "", "")
	want(c, 401, "token of a removed admin")

	// the Students screen must not reach admin accounts
	aid, err := db.createStaff("Teacher", "teacher1", "9876543210", "", "secret123")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/admin/students/" + strconv.FormatInt(aid, 10)
	c, _ = do("DELETE", path, "admintok", "", "")
	want(c, 404, "delete an admin as a student")
	c, _ = do("POST", path+"/reset", "admintok", "", "")
	want(c, 404, "reset an admin as a student")
	c, m = do("GET", "/api/admin/students", "admintok", "", "")
	want(c, 200, "list students")
	if len(m["items"].([]any)) != 0 {
		t.Fatal("admin listed as a student", m)
	}
}

func TestFillPaperYears(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	paper := func(id, name, typ string) Node {
		return Node{ID: id, ParentID: "root", Name: name, Material: typ}
	}
	items := []Node{
		paper("a", "Science 2025 Question Paper (Set 31-1-1).pdf", "papers"),
		paper("b", "Classx_Official.pdf", "papers"),
		paper("c", "Scan 20251215.pdf", "papers"),
		paper("d", "Notes 2024.pdf", "notes"),
		paper("e", "Sample_2024.pdf", "papers"),
		paper("f", "Board 2023.pdf", "papers"),
	}
	if err := db.setMeta("f", Meta{Year: 2022, Author: "A"}); err != nil {
		t.Fatal(err)
	}
	if err := db.setMeta("e", Meta{Difficulty: "hard"}); err != nil {
		t.Fatal(err)
	}
	if err := db.applySync(items); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]Meta{"a": {Year: 2025}, "b": {}, "c": {}, "d": {},
		"e": {Year: 2024, Difficulty: "hard"}, "f": {Year: 2022, Author: "A"}} {
		if got := db.getMeta(id); got != want {
			t.Errorf("%s: %+v, want %+v", id, got, want)
		}
	}
}
