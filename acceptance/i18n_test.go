package acceptance

import (
	"encoding/json/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const webDir = "../internal/web"

func messages(t *testing.T, lang string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(webDir, "messages", lang+".json"))
	if err != nil {
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("%s.json: %v", lang, err)
	}
	return m
}

var templateKey = regexp.MustCompile(`\bt\s+"([^"]+)"`)

// AC-9: every key exists, non-empty, in both languages, and every key a template uses exists.
func TestEveryKeyInBothLanguages(t *testing.T) {
	vi, en := messages(t, "vi"), messages(t, "en")
	if len(vi) == 0 {
		t.Fatal("vi has 0 keys")
	}
	for k := range vi {
		if strings.TrimSpace(vi[k]) == "" {
			t.Errorf("vi: %q is empty", k)
		}
		if strings.TrimSpace(en[k]) == "" {
			t.Errorf("en: %q is missing or empty", k)
		}
	}
	for k := range en {
		if _, ok := vi[k]; !ok {
			t.Errorf("vi: %q is missing", k)
		}
	}
	files, _ := filepath.Glob(filepath.Join(webDir, "templates", "*.html"))
	for _, f := range files {
		data, _ := os.ReadFile(f)
		for _, m := range templateKey.FindAllStringSubmatch(string(data), -1) {
			if _, ok := vi[m[1]]; !ok {
				t.Errorf("%s uses %q, which is not in the message files", filepath.Base(f), m[1])
			}
		}
	}
}

var (
	action    = regexp.MustCompile(`(?s)\{\{.*?\}\}`)
	codeBlock = regexp.MustCompile(`(?is)<(script|style)\b.*?</(script|style)>`)
	tag       = regexp.MustCompile(`(?s)<[^>]*>`)
	textAttr  = regexp.MustCompile(`\b(placeholder|aria-label|title|alt)="([^"{]*)"`)
)

// AC-9: no user-visible text in templates outside the message files.
func TestPagesHaveNoHardCodedText(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(webDir, "templates", "*.html"))
	if len(files) < 2 {
		t.Fatalf("found %d templates, want Login and Home at least", len(files))
	}
	noHardCodedText(t, files)
}

// AC-9: the same for the Admin pages (C-01-012).
func TestAdminPagesHaveNoHardCodedText(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(webDir, "templates", "admin*.html"))
	if len(files) == 0 {
		t.Fatal("found no Admin templates (templates/admin*.html)")
	}
	noHardCodedText(t, files)
}

func noHardCodedText(t *testing.T, files []string) {
	t.Helper()
	for _, f := range files {
		data, _ := os.ReadFile(f)
		src := action.ReplaceAllString(string(data), "")
		for _, m := range textAttr.FindAllStringSubmatch(src, -1) {
			if strings.TrimSpace(m[2]) != "" {
				t.Errorf("%s: hard-coded %s=%q", filepath.Base(f), m[1], m[2])
			}
		}
		text := tag.ReplaceAllString(codeBlock.ReplaceAllString(src, ""), "")
		if text = strings.Join(strings.Fields(text), " "); text != "" {
			t.Errorf("%s: hard-coded text %q", filepath.Base(f), text)
		}
	}
}

// AC-9: pages open in Vietnamese; an English choice made before sign-in is kept, also in a new browser.
func TestEnglishChoiceSurvivesSignIn(t *testing.T) {
	s := newServer(t, opts{})
	l := s.env.NewLandlord(t)
	b := s.browser(t)
	r := b.get("/login")
	wantStatus(t, r, http.StatusOK)
	if !strings.Contains(r.body, `lang="vi"`) {
		t.Error(`Login does not open in Vietnamese`)
	}
	wantRedirect(t, b.post("/lang", url.Values{"lang": {"en"}, "back": {"/login"}}), "/login")
	if !strings.Contains(b.get("/login").body, `lang="en"`) {
		t.Error("Login did not switch to English")
	}
	wantRedirect(t, b.login(l.Phone, l.Password), "/")
	if !strings.Contains(b.get("/").body, `lang="en"`) {
		t.Error("Home is not in English after signing in")
	}
	fresh := s.withCookie(t, b.session()) // a new browser: session cookie only, no language cookie
	if !strings.Contains(fresh.get("/").body, `lang="en"`) {
		t.Error("the English choice was not saved to her account")
	}
}
