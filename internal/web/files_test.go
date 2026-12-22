package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFiles(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "files")
	s := &Server{opt: Options{Login: "owner@example.com", Origin: "https://desk.example:8443", Files: dir}}
	h := s.Handler()
	do := func(method, path, body string, hdr ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set(LoginHeader, "owner@example.com")
		r.Header.Set("Origin", "https://desk.example:8443")
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	list := func() (names []string) {
		var got struct{ Files []fileInfo }
		if w := do("GET", "/files", ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("list = %d %q", w.Code, w.Body)
		}
		for _, f := range got.Files {
			names = append(names, f.Name)
		}
		return names
	}
	if got := list(); len(got) != 0 {
		t.Errorf("before the directory is there, files = %q", got)
	}

	// Another site's page, or another login, sends and gets nothing.
	if w := do("POST", "/files/a.txt", "x", "Origin", "https://evil.example"); w.Code != http.StatusForbidden {
		t.Errorf("another origin: %d", w.Code)
	}
	if w := do("POST", "/files/a.txt", "x", LoginHeader, "someone@else.com"); w.Code != http.StatusForbidden {
		t.Errorf("another login: %d", w.Code)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("a refused file made the directory")
	}

	// The same name twice is two files.
	for i, want := range []string{"a b.txt", "a b (1).txt"} {
		w := do("POST", "/files/a%20b.txt", strings.Repeat("x", i+1))
		var got fileInfo
		if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusCreated || err != nil || got.Name != want || got.Size != int64(i+1) {
			t.Errorf("upload %d = %d %+v, want %q", i, w.Code, got, want)
		}
	}
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("directory = %v, %v; want 0700", fi, err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "a b.txt")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("file = %v, %v; want 0600", fi, err)
	}
	// A path in the name goes nowhere.
	do("POST", "/files/"+url.PathEscape("../../out.txt"), "x")
	if _, err := os.Stat(filepath.Join(dir, "out.txt")); err != nil {
		t.Errorf("a name with a path: %v", err)
	}

	w := do("GET", "/files/a%20b%20(1).txt", "")
	if w.Code != 200 || w.Body.String() != "xx" || w.Header().Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("download = %d %q %v", w.Code, w.Body, w.Header())
	}

	// Neither hidden files, directories, links nor anything outside is there to get.
	secret := filepath.Join(top, "secret")
	_ = os.WriteFile(secret, []byte("s"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, ".hidden"), []byte("s"), 0o600)
	_ = os.Symlink(secret, filepath.Join(dir, "link"))
	_ = os.Mkdir(filepath.Join(dir, "sub"), 0o700)
	if got := list(); len(got) != 3 {
		t.Errorf("files = %q, want the three sent and no temporary left", got)
	}
	for _, name := range []string{".hidden", "link", "sub", "../secret", "..", "nothing"} {
		if w := do("GET", "/files/"+strings.ReplaceAll(url.PathEscape(name), "..", "%2e%2e"), ""); w.Code == 200 {
			t.Errorf("got %q: %q", name, w.Body)
		}
	}

	// With no directory named there are no files at all.
	s = &Server{opt: Options{Login: "owner@example.com", Origin: "https://desk.example:8443"}}
	h = s.Handler()
	if w := do("GET", "/files", ""); w.Code != http.StatusNotFound {
		t.Errorf("files turned off: %d", w.Code)
	}
}

func TestFileName(t *testing.T) {
	for in, want := range map[string]string{
		"photo.jpg": "photo.jpg", "/etc/passwd": "passwd", `C:\x\y.txt`: "y.txt", "..": "file", "": "file",
		".bashrc": "bashrc", "a\nb\x00.txt": "ab.txt", "naïve 日本.pdf": "naïve 日本.pdf", " x ": "x",
	} {
		if got := fileName(in); got != want {
			t.Errorf("fileName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := fileName(strings.Repeat("日", 200) + ".pdf"); len(got) > 200 || !strings.HasSuffix(got, "日.pdf") {
		t.Errorf("a long name = %d bytes, %q", len(got), got)
	}
}
