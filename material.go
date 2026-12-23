package main

import (
	"regexp"
	"strings"
	"unicode"
)

// Material types shown in the portal.
var materialLabels = map[string]string{
	"notes":      "Class Notes",
	"papers":     "Past Papers",
	"revision":   "Revision Summaries",
	"worksheets": "Worksheets",
	"qbank":      "Question Bank",
}

// materialKeys is the order the types are listed in.
var materialKeys = []string{"notes", "papers", "revision", "worksheets", "qbank"}

var materialRules = []struct {
	kind string
	keys []string
}{
	{"qbank", []string{"question bank", "questionbank", "q bank", "qbank"}},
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

var (
	classRe   = regexp.MustCompile(`(?i)^(class|grade|std|standard)\b[\s.\-]*([0-9]+|[ivx]+)\b|^(nursery|lkg|ukg|pre[\s-]?nursery|kg)\b|^[0-9]+(st|nd|rd|th)\b`)
	chapterRe = regexp.MustCompile(`(?i)^(chapter|ch|unit|lesson|topic|module|part|week)\b`)
)

// classSubject works out the class and subject from a folder path, e.g.
// ["Class 10","Science","Chapter 1"] -> ("Class 10","Science").
func classSubject(segs []string) (class, subject string) {
	ci := -1
	for i, s := range segs {
		if classRe.MatchString(strings.TrimSpace(s)) {
			ci = i
			break
		}
	}
	if ci < 0 && len(segs) > 1 {
		ci = 0
	}
	if ci >= 0 {
		class = strings.TrimSpace(segs[ci])
	}
	for i, s := range segs {
		s = strings.TrimSpace(s)
		if i == ci || s == "" || chapterRe.MatchString(s) || detectMaterial(s, "") != "notes" {
			continue
		}
		return class, s
	}
	return class, ""
}
