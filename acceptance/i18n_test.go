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

// pageIn reports whether a page is in lang: the <html> element says so and the app name is in that language. Both languages
// appear in every page (the switch's label carries the other one's lang), so a bare lang="…" proves nothing.
func pageIn(body, lang string) bool {
	name := map[string]string{"vi": "Quản lý nhà trọ", "en": "Rent Rooms"}[lang]
	return strings.Contains(body, `<html lang="`+lang+`">`) && strings.Contains(body, name)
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
	if !pageIn(r.body, "vi") {
		t.Error(`Login does not open in Vietnamese`)
	}
	wantRedirect(t, b.post("/lang", url.Values{"lang": {"en"}, "back": {"/login"}}), "/login")
	if !pageIn(b.get("/login").body, "en") {
		t.Error("Login did not switch to English")
	}
	wantRedirect(t, b.login(l.Phone, l.Password), "/")
	if !pageIn(b.get("/").body, "en") {
		t.Error("Home is not in English after signing in")
	}
	fresh := s.withCookie(t, b.session()) // a new browser: session cookie only, no language cookie
	if !pageIn(fresh.get("/").body, "en") {
		t.Error("the English choice was not saved to her account")
	}
}

// FR-7: only a switch made while signed out is saved at sign-in. An old choice left on a device doesn't overwrite a newer one
// made elsewhere.
func TestOldLangCookieDoesNotOverwrite(t *testing.T) {
	s := newServer(t, opts{})
	l := s.env.NewLandlord(t)
	a := s.browser(t)
	wantRedirect(t, a.post("/lang", url.Values{"lang": {"en"}, "back": {"/login"}}), "/login")
	wantRedirect(t, a.login(l.Phone, l.Password), "/")
	if !pageIn(a.get("/").body, "en") {
		t.Fatal("the choice made before sign-in was not used")
	}
	wantRedirect(t, a.post("/logout", nil), "/login")
	b := s.browser(t) // her other device: she switches back to Vietnamese there
	wantRedirect(t, b.login(l.Phone, l.Password), "/")
	wantRedirect(t, b.post("/lang", url.Values{"lang": {"vi"}, "back": {"/"}}), "/")
	wantRedirect(t, a.login(l.Phone, l.Password), "/") // device A still has its old lang cookie, untouched this time
	if !pageIn(a.get("/").body, "vi") {
		t.Error("an old language cookie overwrote her newer choice")
	}
}

// The switch returns to the page it was pressed on.
func TestLangSwitchReturnsToPage(t *testing.T) {
	s := newServer(t, opts{})
	_, b := signedIn(t, s)
	for path, body := range map[string]string{"/login": s.browser(t).get("/login").body, "/": b.get("/").body} {
		if !strings.Contains(body, `name="back" value="`+path+`"`) {
			t.Errorf("the language switch on %s does not return to %s", path, path)
		}
	}
}
