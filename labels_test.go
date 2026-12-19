package main

import (
	"bytes"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestLabels(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &App{cfg: Config{AdminToken: "tok"}, db: db, limits: newLimiter(100), authLimits: newLimiter(100)}
	put := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("PUT", "/api/admin/labels", bytes.NewReader([]byte(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Admin-Token", "tok")
		rec := httptest.NewRecorder()
		a.adminSetLabels(rec, req)
		return rec
	}
	get := func() string {
		rec := httptest.NewRecorder()
		a.publicLabels(rec, httptest.NewRequest("GET", "/api/labels", nil))
		return rec.Body.String()
	}
	if g := get(); !strings.Contains(g, `"class":"Class"`) || !strings.Contains(g, `"type":"Type"`) {
		t.Fatalf("defaults wrong: %s", g)
	}
	if rec := put(`{"class":"Standard","subject":"Course","type":"Category"}`); rec.Code != 200 {
		t.Fatalf("save failed: %d %s", rec.Code, rec.Body.String())
	}
	if g := get(); !strings.Contains(g, `"class":"Standard"`) || !strings.Contains(g, `"subject":"Course"`) || !strings.Contains(g, `"type":"Category"`) {
		t.Fatalf("custom labels not returned: %s", g)
	}
	if rec := put(`{"class":"","subject":"Course","type":"` + strings.Repeat("x", 30) + `"}`); rec.Code != 400 {
		t.Fatalf("too-long heading accepted: %d", rec.Code)
	}
	put(`{"class":"","subject":"","type":""}`)
	if g := get(); !strings.Contains(g, `"class":"Class"`) || !strings.Contains(g, `"subject":"Subject"`) {
		t.Fatalf("reset to defaults failed: %s", g)
	}
	// unauthenticated writes are refused
	req := httptest.NewRequest("PUT", "/api/admin/labels", bytes.NewReader([]byte(`{"class":"Hack"}`)))
	rec := httptest.NewRecorder()
	a.adminSetLabels(rec, req)
	if rec.Code != 401 || strings.Contains(get(), "Hack") {
		t.Fatalf("anonymous write allowed: %d", rec.Code)
	}
}
