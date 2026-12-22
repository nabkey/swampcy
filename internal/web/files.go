package web

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Files to and from the desktop: the page lists one directory, sends files into it
// and fetches files from it. Only that directory, only the plain files in it, and
// never writing over one. Their names are not logged.

// maxUpload is the largest file taken.
const maxUpload = 2 << 30

// fileInfo is one file, as the page lists it.
type fileInfo struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// fileName is what a name sent by a page is kept under: its last part, with
// nothing that hides it or cannot be shown, and at most 200 bytes with its
// extension kept.
func fileName(s string) string {
	s = strings.ToValidUTF8(s, "_")
	s = s[strings.LastIndexAny(s, `/\`)+1:]
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(s), "."))
	if s == "" {
		return "file"
	}
	if ext := filepath.Ext(s); len(s) > 200 {
		if len(ext) > 20 {
			ext = ""
		}
		stem := s[:200-len(ext)]
		for !utf8.ValidString(stem) {
			stem = stem[:len(stem)-1]
		}
		s = stem + ext
	}
	return s
}

// listed reports whether a name in the directory is one the page may see.
func listed(name string) bool {
	return name != "" && name[0] != '.' && !strings.ContainsAny(name, "/\\\x00")
}

// filesRoot opens the directory. What is opened through it cannot be outside it,
// by a symbolic link either. The directory is made, for the user alone, when a
// file is first sent (create).
func (s *Server) filesRoot(create bool) (*os.Root, error) {
	if create {
		if err := os.MkdirAll(s.opt.Files, 0o700); err != nil {
			return nil, err
		}
	}
	return os.OpenRoot(s.opt.Files)
}

func (s *Server) filesFailed(w http.ResponseWriter, what string, err error) {
	s.log().Warn("files", "what", what, "err", pathless(err))
	http.Error(w, "could not "+what, http.StatusInternalServerError)
}

// pathless is an error without the name of the file it is about.
func pathless(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err
	}
	return err
}

func (s *Server) listFiles(w http.ResponseWriter, _ *http.Request) {
	out := struct {
		Dir   string     `json:"dir"`
		Files []fileInfo `json:"files"`
	}{Dir: s.opt.Files, Files: []fileInfo{}}
	if home, err := os.UserHomeDir(); err == nil {
		if rest, ok := strings.CutPrefix(out.Dir, home+"/"); ok {
			out.Dir = "~/" + rest
		}
	}
	ents, err := os.ReadDir(s.opt.Files)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.filesFailed(w, "list the files", err)
		return
	}
	for _, e := range ents {
		if !e.Type().IsRegular() || !listed(e.Name()) {
			continue
		}
		if fi, err := e.Info(); err == nil {
			out.Files = append(out.Files, fileInfo{e.Name(), fi.Size(), fi.ModTime()})
		}
	}
	slices.SortFunc(out.Files, func(a, b fileInfo) int {
		return cmp.Or(b.Modified.Compare(a.Modified), cmp.Compare(a.Name, b.Name))
	})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Server) sendFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !listed(name) {
		http.NotFound(w, r)
		return
	}
	root, err := s.filesRoot(false)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	// Looked at before it is opened: opening a pipe would wait for its writer.
	if fi, err := root.Lstat(name); err != nil || !fi.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	f, err := root.Open(name)
	if err != nil {
		s.filesFailed(w, "read the file", err)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	// Always saved, never shown: a page among the files must not run as this one.
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", cmp.Or(mime.FormatMediaType("attachment", map[string]string{"filename": name}), "attachment"))
	h.Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

func (s *Server) takeFile(w http.ResponseWriter, r *http.Request) {
	// As for the WebSocket: another site's page must not be able to send files here
	// through the owner's browser.
	if origin := r.Header.Get("Origin"); origin != s.opt.Origin {
		s.log().Warn("refused", "origin", origin, "path", "/files", "peer", r.RemoteAddr)
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.ContentLength > maxUpload {
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
		return
	}
	root, err := s.filesRoot(true)
	if err != nil {
		s.filesFailed(w, "make the directory", err)
		return
	}
	defer root.Close()
	name, n, err := keep(root, fileName(r.PathValue("name")), http.MaxBytesReader(w, r.Body, maxUpload))
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		s.filesFailed(w, "save the file", err)
		return
	}
	s.log().Info("file received", "bytes", n)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(fileInfo{Name: name, Size: n, Modified: time.Now()})
}

// keep writes a file under name, or "name (1)" and so on when that is taken. It is
// written under a hidden name first, so that nothing half received is ever seen
// under its own.
func keep(root *os.Root, name string, from io.Reader) (string, int64, error) {
	var b [8]byte
	_, _ = rand.Read(b[:])
	tmp := ".upload-" + hex.EncodeToString(b[:])
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, err
	}
	defer root.Remove(tmp)
	n, err := io.Copy(f, from)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", 0, err
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := range 1000 {
		if i > 0 {
			name = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		// A link, not a rename: it fails when the name is taken.
		if err = root.Link(tmp, name); !errors.Is(err, fs.ErrExist) {
			return name, n, err
		}
	}
	return "", 0, err
}
