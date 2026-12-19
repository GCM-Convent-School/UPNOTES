package main

import (
	"regexp"
	"strconv"
	"strings"
)

// Auto-filing: when an admin uploads notes without choosing a class / subject / type,
// they are worked out from the file name (and title) so the Drive folders
// Class / Subject / Type are created and filled automatically.

const (
	unsortedClass   = "Unsorted"
	unsortedSubject = "General"
)

var roman = map[string]int{"i": 1, "ii": 2, "iii": 3, "iv": 4, "v": 5, "vi": 6, "vii": 7, "viii": 8, "ix": 9, "x": 10, "xi": 11, "xii": 12}

var (
	// "class 10", "class-x", "grade9", "std 8", "10th", "xii"
	classWordFind = regexp.MustCompile(`(?i)\b(?:class|grade|std|standard|cl)[\s._\-]*([0-9]{1,2}|xii|xi|ix|x|viii|vii|vi|iv|v|iii|ii|i)(?:st|nd|rd|th)?\b`)
	classOrdFind  = regexp.MustCompile(`(?i)\b([0-9]{1,2})(?:st|nd|rd|th)\b`)
	classKG       = regexp.MustCompile(`(?i)\b(pre[\s\-]?nursery|nursery|lkg|ukg)\b`)
)

// Standard CBSE subjects: the first alias that appears in the name wins; longer phrases come first.
var subjectAliases = []struct {
	subject string
	keys    []string
}{
	{"Social Science", []string{"social science", "social studies", "social sci", "sst", "s.st"}},
	{"Computer Science", []string{"computer science", "computer", "informatics practices", "info practices", "comp sci", "cs", "i.p."}},
	{"Business Studies", []string{"business studies", "business"}},
	{"Physical Education", []string{"physical education", "phy edu", "p.e."}},
	{"Accountancy", []string{"accountancy", "accounts"}},
	{"Mathematics", []string{"mathematics", "maths", "math"}},
	{"Science", []string{"science", "sci"}},
	{"English", []string{"english", "eng", "grammar", "literature"}},
	{"Hindi", []string{"hindi"}},
	{"Punjabi", []string{"punjabi"}},
	{"Sanskrit", []string{"sanskrit"}},
	{"Physics", []string{"physics"}},
	{"Chemistry", []string{"chemistry"}},
	{"Biology", []string{"biology", "bio"}},
	{"Economics", []string{"economics", "eco"}},
	{"History", []string{"history"}},
	{"Geography", []string{"geography", "geo"}},
	{"Political Science", []string{"political science", "polity", "civics"}},
	{"EVS", []string{"evs", "environmental studies", "environmental science"}},
	{"General Knowledge", []string{"general knowledge", "gk"}},
	{"Art", []string{"drawing", "art"}},
}

func normaliseClassNo(n int) string {
	if n >= 1 && n <= 12 {
		return "Class " + strconv.Itoa(n)
	}
	return ""
}

// detectClass finds the class named in free text, or "".
func detectClass(text string) string {
	if m := classKG.FindStringSubmatch(text); m != nil {
		return strings.ToUpper(m[1])
	}
	if m := classWordFind.FindStringSubmatch(text); m != nil {
		v := strings.ToLower(m[1])
		if n, err := strconv.Atoi(v); err == nil {
			return normaliseClassNo(n)
		}
		if n, ok := roman[v]; ok {
			return normaliseClassNo(n)
		}
	}
	if m := classOrdFind.FindStringSubmatch(text); m != nil {
		n, _ := strconv.Atoi(m[1])
		return normaliseClassNo(n)
	}
	return ""
}

func hasWord(text, key string) bool {
	re, err := regexp.Compile(`(?i)(^|[^a-z])` + regexp.QuoteMeta(key) + `([^a-z]|$)`)
	return err == nil && re.MatchString(text)
}

// detectSubject returns a standard subject name found in text, or "".
// For classes 9-10 history/geography/civics/economics belong to Social Science.
func detectSubject(text, class string) string {
	for _, s := range subjectAliases {
		for _, k := range s.keys {
			if hasWord(text, k) {
				switch s.subject {
				case "History", "Geography", "Political Science", "Economics":
					if n := classNumber(class); n >= 6 && n <= 10 {
						return "Social Science"
					}
				}
				return s.subject
			}
		}
	}
	return ""
}

func classNumber(class string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(class, "Class "))
	return n
}

// detectNotes works out class, subject and type from a file name (and optional title).
// Any part it cannot find is returned empty so the caller can use what the admin chose.
func detectNotes(filename, title string) (class, subject, typ string) {
	text := strings.NewReplacer("_", " ", "-", " ", ".", " ").Replace(strings.TrimSuffix(pathBase(filename), pathExt(filename)) + " " + title)
	class = detectClass(text)
	subject = detectSubject(text, class)
	if k := detectMaterial(text, ""); k != "notes" {
		typ = k
	}
	return
}

var (
	chapterFind = regexp.MustCompile(`(?i)\b(chapter|chap|ch|unit|lesson|topic)[\s._\-]*([0-9]{1,3})\b`)
	chapterOnly = regexp.MustCompile(`(?i)^(chapter|chap|ch|unit|lesson|topic)[\s._\-]*([0-9]{1,3})$`)
)

func chapterWord(w string) string {
	switch strings.ToLower(w) {
	case "unit":
		return "Unit"
	case "lesson":
		return "Lesson"
	case "topic":
		return "Topic"
	}
	return "Chapter"
}

// normChapter tidies a chapter / topic name typed by an admin: "ch 3" -> "Chapter 3".
// Anything else (e.g. "Light - Reflection") is kept as written.
func normChapter(s string) string {
	s = cleanText(s, 60)
	s = strings.NewReplacer("/", "-", "\\", "-").Replace(s) // a chapter name must not create sub-folders
	if m := chapterOnly.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
		n, _ := strconv.Atoi(m[2])
		return chapterWord(m[1]) + " " + strconv.Itoa(n)
	}
	return strings.TrimSpace(s)
}

// detectChapter finds "Chapter 3", "Ch-3", "Unit 2" ... in a file name; "" if none.
func detectChapter(filename, title string) string {
	text := strings.NewReplacer("_", " ", "-", " ", ".", " ").Replace(strings.TrimSuffix(pathBase(filename), pathExt(filename)) + " " + title)
	if m := chapterFind.FindStringSubmatch(text); m != nil {
		n, _ := strconv.Atoi(m[2])
		return chapterWord(m[1]) + " " + strconv.Itoa(n)
	}
	return ""
}
