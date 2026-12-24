package main

// Write endpoints of /api/v1. They need a token with the "write" scope and reuse the admin
// panel's logic, so the validation rules are the same in both places.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
)

type capture struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *capture) Header() http.Header         { return c.header }
func (c *capture) WriteHeader(s int)           { c.status = s }
func (c *capture) Write(b []byte) (int, error) { return c.body.Write(b) }

var errCodes = map[int]string{400: "bad_request", 404: "not_found", 409: "conflict", 413: "too_large", 415: "unsupported_media_type", 502: "upstream_error"}

// asV1 runs an admin handler and rewrites its reply into the API's {data} / {error} shape.
func asV1(w http.ResponseWriter, r *http.Request, h http.HandlerFunc) {
	c := &capture{header: http.Header{}, status: 200}
	h(c, r)
	if c.status == http.StatusNoContent {
		w.WriteHeader(c.status)
		return
	}
	if c.status >= 400 {
		var e struct{ Error string }
		json.Unmarshal(c.body.Bytes(), &e)
		code := errCodes[c.status]
		if code == "" {
			code = "internal"
		}
		apiErr(w, c.status, code, e.Error)
		return
	}
	writeJSON(w, c.status, map[string]any{"data": json.RawMessage(c.body.Bytes())})
}

func (a *App) registerV1Write(mux *http.ServeMux) {
	for pattern, h := range map[string]http.HandlerFunc{
		"POST /api/v1/files":            a.upload,
		"PATCH /api/v1/files/{id}":      a.v1UpdateFile,
		"DELETE /api/v1/files/{id}":     a.v1DeleteFile,
		"POST /api/v1/notices":          a.addNotice,
		"DELETE /api/v1/notices/{id}":   a.deleteNotice,
		"POST /api/v1/notices/{id}/pin": a.pinNotice,
	} {
		mux.HandleFunc(pattern, a.v1(func(w http.ResponseWriter, r *http.Request) { asV1(w, r, h) }, scopeWrite))
	}
}

// v1UpdateFile is a partial update: fields left out keep their current value.
func (a *App) v1UpdateFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		jerr(w, 400, "bad id")
		return
	}
	var in struct {
		Class, Subject, Type, Name *string
		Year                       *int
		Difficulty, Author         *string
	}
	if !readJSON(w, r, &in, 2048) {
		return
	}
	n, err := a.db.getNode(id)
	if err != nil || n.IsFolder {
		jerr(w, 404, "file not found")
		return
	}
	pick := func(p *string, cur string) string {
		if p == nil {
			return cur
		}
		return *p
	}
	body, _ := json.Marshal(map[string]any{"class": pick(in.Class, n.Class), "subject": pick(in.Subject, n.Subject),
		"type": pick(in.Type, ""), "name": pick(in.Name, ""), "year": in.Year, "difficulty": in.Difficulty, "author": in.Author})
	r2 := r.Clone(r.Context())
	r2.Body = io.NopCloser(bytes.NewReader(body))
	a.assign(w, r2)
}

// v1DeleteFile removes any file, including ones synced from Drive. The Drive copy is trashed.
func (a *App) v1DeleteFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		jerr(w, 400, "bad id")
		return
	}
	n, err := a.db.getNode(id)
	if err != nil || n.IsFolder {
		jerr(w, 404, "file not found")
		return
	}
	a.removeFile(w, r, id)
}
