package main

import (
	"net/http"
	"strings"
	"unicode/utf8"
)

// Headings for the three ways notes are organised. Admins can rename them in the
// Settings tab (e.g. "Class" -> "Standard"); they are used on the upload form and on
// the student portal's filters. Empty means "use the default".

var labelDefaults = map[string]string{"class": "Class", "subject": "Subject", "type": "Type"}

const labelMaxLen = 24

func (a *App) labels() map[string]string {
	out := map[string]string{}
	for k, def := range labelDefaults {
		if v := a.db.getSetting("label_" + k); v != "" {
			out[k] = v
		} else {
			out[k] = def
		}
	}
	return out
}

// publicLabels is read by the student portal and the admin panel.
func (a *App) publicLabels(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	writeJSON(w, 200, a.labels())
}

func (a *App) adminSetLabels(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	var in map[string]string
	if !readJSON(w, r, &in, 2048) {
		return
	}
	vals := map[string]string{}
	for k := range labelDefaults {
		v := cleanText(strings.TrimSpace(in[k]), 60)
		if utf8.RuneCountInString(v) > labelMaxLen {
			jerr(w, 400, "each heading can have at most 24 characters")
			return
		}
		if v == labelDefaults[k] {
			v = "" // back to default
		}
		vals[k] = v
	}
	for k, v := range vals {
		if v == "" {
			a.db.delSettings("label_" + k)
		} else {
			a.db.setSetting("label_"+k, v)
		}
	}
	writeJSON(w, 200, a.labels())
}
