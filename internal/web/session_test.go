package web

import "testing"

// SPEC-01 §3 /lang: back is a local path only. Browsers drop tabs and newlines inside a URL and read "\" as "/", so those
// must not turn a path into another host.
func TestLocalPath(t *testing.T) {
	for back, want := range map[string]string{
		"/": "/", "/login": "/login", "/admin": "/admin", "/admin/landlords/new?x=1": "/admin/landlords/new?x=1",
		"": "/", "login": "/", "https://evil.example": "/", "//evil.example": "/", `/\evil.example`: "/",
		"/\t/evil.example": "/", "/\n/evil.example": "/", "/\r/evil.example": "/", " //evil.example": "/",
		"/%09/evil.example":   "/%09/evil.example", // stays a path: the browser doesn't decode %09 into a host
		"javascript:alert(1)": "/", "/\x00/evil.example": "/",
	} {
		if got := localPath(back); got != want {
			t.Errorf("localPath(%q) = %q, want %q", back, got, want)
		}
	}
}
