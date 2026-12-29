package main

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func staticGet(h http.Handler, path, ifNoneMatch string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	if ifNoneMatch != "" {
		r.Header.Set("If-None-Match", ifNoneMatch)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// Every embedded file (including ones added later) must revalidate by content hash.
func TestStaticETags(t *testing.T) {
	sub, _ := fs.Sub(staticFS, "static")
	h := (&App{static: sub}).routes()
	paths := []string{"/", "/admin", "/favicon.svg"}
	fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			paths = append(paths, "/static/"+p)
		}
		return err
	})
	for _, p := range paths {
		w := staticGet(h, p, "")
		tag := w.Header().Get("ETag")
		if w.Code != 200 || tag == "" || w.Header().Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s: code=%d etag=%q cache=%q", p, w.Code, tag, w.Header().Get("Cache-Control"))
		}
		for _, inm := range []string{tag, "W/" + tag} { // proxies that compress weaken the tag
			if w := staticGet(h, p, inm); w.Code != http.StatusNotModified || w.Body.Len() != 0 {
				t.Fatalf("%s If-None-Match %s: code=%d body=%d bytes", p, inm, w.Code, w.Body.Len())
			}
		}
		if w := staticGet(h, p, `"stale"`); w.Code != 200 || w.Body.Len() == 0 {
			t.Fatalf("%s with old etag: code=%d", p, w.Code)
		}
	}
}

// A new process with a changed file (a deploy) must not answer 304 to the old tag.
func TestStaticETagChangesWithContent(t *testing.T) {
	serve := func(body string) http.Handler {
		return (&App{static: fstest.MapFS{"app.js": {Data: []byte(body)}}}).routes()
	}
	old := staticGet(serve("one"), "/static/app.js", "").Header().Get("ETag")
	w := staticGet(serve("two"), "/static/app.js", old)
	if w.Code != 200 || w.Header().Get("ETag") == old || !strings.Contains(w.Body.String(), "two") {
		t.Fatalf("code=%d etag=%q body=%q", w.Code, w.Header().Get("ETag"), w.Body.String())
	}
}
