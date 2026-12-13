package main

import (
	"encoding/json"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Every French text of the page must have its English version in enText.
func TestUIStringsTranslated(t *testing.T) {
	b, err := os.ReadFile("ui/index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	found := map[string]bool{}
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`data-(?:t|ph)="([^"]+)"`),
		regexp.MustCompile(`\bt\("((?:[^"\\]|\\.)+)"\)`),
		regexp.MustCompile(`\btf\("((?:[^"\\]|\\.)+)"`),
	} {
		for _, m := range re.FindAllStringSubmatch(page, -1) {
			s := m[1]
			if strings.HasPrefix(re.String(), "data") {
				s = html.UnescapeString(s)
			} else {
				_ = json.Unmarshal([]byte(`"`+s+`"`), &s)
			}
			found[s] = true
		}
	}
	// the source hints, listed in the HINTS array
	if i := strings.Index(page, "const HINTS = ["); i >= 0 {
		j := strings.Index(page[i:], "];")
		for _, m := range regexp.MustCompile(`"((?:[^"\\]|\\.)+)"`).FindAllStringSubmatch(page[i:i+j], -1) {
			found[m[1]] = true
		}
	}
	// the help bubbles: data-tip attributes and the TIPS table, whose every
	// key must be the label of an element of the page
	for _, m := range regexp.MustCompile(`data-tip="([^"]+)"`).FindAllStringSubmatch(page, -1) {
		found[html.UnescapeString(m[1])] = true
	}
	labels := map[string]bool{}
	for _, m := range regexp.MustCompile(`data-t="([^"]+)"`).FindAllStringSubmatch(page, -1) {
		labels[html.UnescapeString(m[1])] = true
	}
	if i := strings.Index(page, "const TIPS = {"); i < 0 {
		t.Error("table TIPS introuvable")
	} else {
		j := strings.Index(page[i:], "\n};")
		for _, m := range regexp.MustCompile(`(?m)^  ("(?:[^"\\]|\\.)*"): ("(?:[^"\\]|\\.)*"),$`).FindAllStringSubmatch(page[i:i+j], -1) {
			var k, v string
			_ = json.Unmarshal([]byte(m[1]), &k)
			_ = json.Unmarshal([]byte(m[2]), &v)
			found[v] = true
			if !labels[k] {
				t.Errorf("infobulle sans élément : %q", k)
			}
		}
	}
	if i := strings.Index(page, `sUp.dataset.tip = "`); i >= 0 {
		s := page[i+len(`sUp.dataset.tip = "`):]
		found[s[:strings.Index(s, `"`)]] = true
	}
	var missing []string
	for s := range found {
		if _, ok := enText[s]; !ok {
			missing = append(missing, s)
		}
	}
	sort.Strings(missing)
	for _, s := range missing {
		t.Errorf("pas de traduction : %q", s)
	}
	if len(found) < 100 {
		t.Errorf("seulement %d textes trouvés dans la page, l'extraction est cassée ?", len(found))
	}
}

// Every French message of the Go code (T and Tf) must have its English
// version too.
func TestGoStringsTranslated(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	re := regexp.MustCompile(`\bTf?\(("(?:[^"\\]|\\.)*")`)
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			s, err := strconv.Unquote(m[1])
			if err != nil {
				t.Errorf("%s : %s", f, m[1])
				continue
			}
			n++
			if _, ok := enText[s]; !ok {
				t.Errorf("%s : pas de traduction : %q", f, s)
			}
		}
	}
	if n < 50 {
		t.Errorf("seulement %d messages trouvés, l%sextraction est cassée ?", n, "'")
	}
}

// Writes the dictionary for the browser preview (go test -run Dict with DICT_OUT).
func TestDumpDict(t *testing.T) {
	out := os.Getenv("DICT_OUT")
	if out == "" {
		t.Skip()
	}
	b, _ := json.Marshal(enText)
	if err := os.WriteFile(out, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
