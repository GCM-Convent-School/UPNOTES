package main

import (
	"strings"
	"unicode"
)

// Material types shown in the portal.
var materialLabels = map[string]string{
	"notes":      "Class Notes",
	"papers":     "Past Papers",
	"revision":   "Revision Summaries",
	"worksheets": "Worksheets",
}

var materialRules = []struct {
	kind string
	keys []string
}{
	{"papers", []string{"past paper", "pastpaper", "previous year", "pyq", "question paper", "sample paper", "board paper", "model paper", "exam paper", "mock test", "pre-board", "preboard"}},
	{"worksheets", []string{"worksheet", "assignment", "practice", "exercise", "homework", "activity sheet"}},
	{"revision", []string{"revision", "summary", "summaries", "cheat sheet", "cheatsheet", "quick notes", "formula", "mind map", "mindmap", "important questions", "key points"}},
}

func detectMaterial(name, folderPath string) string {
	n := strings.ToLower(name)
	p := strings.ToLower(folderPath)
	for _, text := range []string{n, p} {
		for _, r := range materialRules {
			for _, k := range r.keys {
				if strings.Contains(text, k) {
					return r.kind
				}
			}
		}
	}
	return "notes"
}

// naturalLess sorts "Chapter 2" before "Chapter 10".
func naturalLess(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if isDigit(a[i]) && isDigit(b[j]) {
			si := i
			for i < len(a) && isDigit(a[i]) {
				i++
			}
			sj := j
			for j < len(b) && isDigit(b[j]) {
				j++
			}
			x, y := strings.TrimLeft(a[si:i], "0"), strings.TrimLeft(b[sj:j], "0")
			if len(x) != len(y) {
				return len(x) < len(y)
			}
			if x != y {
				return x < y
			}
			continue
		}
		if a[i] != b[j] {
			return a[i] < b[j]
		}
		i++
		j++
	}
	return len(a)-i < len(b)-j
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func cleanName(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}
