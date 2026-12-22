package desktop

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// siteFile is the settings file: for each site, whether swampcy acts there as a
// person would. EverySite's entry is for sites with none of their own.
type siteFile struct {
	AsHuman map[string]bool `json:"as_human"`
	// Limits are the owner's, edited by hand: no tool changes them.
	Limits map[string]Limit `json:"limits,omitempty"`
}

// Limit is what the owner lets agents do on a site.
type Limit string

const (
	Allowed  Limit = "allowed"   // anything, where a wider setting says less
	ReadOnly Limit = "read_only" // look and scroll
	Blocked  Limit = "blocked"   // neither act nor look
)

// tidy checks the limits and puts their sites as SiteName does. A limit that is
// misspelt is an error, since it would otherwise limit nothing.
func (f *siteFile) tidy() error {
	limits := map[string]Limit{}
	for site, l := range f.Limits {
		name, err := SiteName(site)
		if err != nil {
			return err
		}
		if l != Allowed && l != ReadOnly && l != Blocked {
			return fmt.Errorf("limit %q for %s: want allowed, read_only or blocked", l, site)
		}
		limits[name] = l
	}
	f.Limits = limits
	return nil
}

// Sites keeps, by site, whether swampcy acts as a person would there, in a JSON
// file that every swampcy of the user shares: it is read again whenever it has
// changed, and written whole. It is one switch a site: everything a person's
// hand does differently (the pointer's path, where clicks land, the pace of
// typing and its slips, the wheel, sliders) goes on and off together.
type Sites struct {
	Path string

	mu    sync.Mutex
	stamp time.Time
	size  int64
	data  siteFile
	err   error
	known bool // data has been read, or there was no file
}

// EverySite names the setting for sites with none of their own.
const EverySite = "*"

// load reads the file when it is not the one last read. A missing file is no settings.
func (s *Sites) load() (siteFile, error) {
	fi, err := os.Stat(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		s.data, s.err, s.stamp, s.size = siteFile{}, nil, time.Time{}, 0
		s.known = true
		return s.data, nil
	}
	if err != nil {
		return siteFile{}, err
	}
	if fi.ModTime().Equal(s.stamp) && fi.Size() == s.size {
		return s.data, s.err
	}
	s.stamp, s.size, s.err = fi.ModTime(), fi.Size(), nil
	var data siteFile
	b, err := os.ReadFile(s.Path)
	if err == nil {
		err = json.Unmarshal(b, &data)
	}
	if err == nil {
		err = data.tidy()
	}
	if err != nil {
		// What was last read stays in force: a file caught half edited must not
		// turn every site's setting off.
		s.err = fmt.Errorf("site settings %s: %w", s.Path, err)
		return s.data, s.err
	}
	s.data, s.known = data, true
	return s.data, nil
}

// For is whether to act as a person on host ("www.example.com", or with a port
// "localhost:3000"), by the most specific site that covers it, or else by
// EverySite. rule names the entry that decided, and is "" when none did.
func (s *Sites) For(host string) (asHuman bool, rule string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.load() // with an error, what was last read
	rule = ruleFor(data.AsHuman, host)
	return data.AsHuman[rule], rule, err
}

// ruleFor is the most specific site of a setting that covers host, else EverySite
// when it has an entry, else "".
func ruleFor[V any](by map[string]V, host string) (rule string) {
	for site := range by {
		if siteCovers(site, host) && len(site) > len(rule) {
			rule = site
		}
	}
	if rule == "" {
		if _, ok := by[EverySite]; ok {
			rule = EverySite
		}
	}
	return rule
}

// Limited reports whether any site has a limit. It is an error when the file has
// never been read and cannot be: there may be limits in it.
func (s *Sites) Limited() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.load()
	if s.known {
		err = nil // what was last read stays in force
	}
	return len(data.Limits) > 0, err
}

// Limit is the limit on host, and the entry that sets it. A window that shows no
// site has none, whatever EverySite's is.
func (s *Sites) Limit(host string) (Limit, string) {
	if host == "" {
		return Allowed, ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, _ := s.load()
	rule := ruleFor(data.Limits, host)
	if rule == "" {
		return Allowed, ""
	}
	return data.Limits[rule], rule
}

// Limits is every limit in the file.
func (s *Sites) Limits() map[string]Limit {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, _ := s.load()
	return data.Limits
}

// siteCovers reports whether a setting for site holds on host: the same host, or
// a subdomain of it. A site with a port covers only that port; one without, all.
func siteCovers(site, host string) bool {
	if host == "" || site == "" || site == EverySite {
		return false
	}
	if !strings.Contains(site, ":") {
		host, _, _ = strings.Cut(host, ":")
	}
	return host == site || strings.HasSuffix(host, "."+site)
}

// All is every setting in the file, and the sites in order, EverySite first.
func (s *Sites) All() (sites []string, asHuman map[string]bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.load() // with an error, what was last read
	for site := range data.AsHuman {
		sites = append(sites, site)
	}
	slices.SortFunc(sites, func(a, b string) int {
		return cmp.Or(cmp.Compare(boolInt(b == EverySite), boolInt(a == EverySite)), cmp.Compare(a, b))
	})
	return sites, data.AsHuman, err
}

// Set says whether to act as a person on a site (or on EverySite), or with nil
// takes the site's setting away.
func (s *Sites) Set(site string, asHuman *bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.load()
	if err != nil {
		return err // not written over: it may be a hand's unfinished edit
	}
	next := siteFile{AsHuman: map[string]bool{}, Limits: data.Limits}
	for k, v := range data.AsHuman {
		next.AsHuman[k] = v
	}
	if asHuman == nil {
		delete(next.AsHuman, site)
	} else {
		next.AsHuman[site] = *asHuman
	}
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	// Written beside and renamed, so no reader sees half a file.
	tmp, err := os.CreateTemp(filepath.Dir(s.Path), ".sites-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), s.Path); err != nil {
		return err
	}
	s.stamp = time.Time{} // read it back
	return nil
}

// SiteName reads what an agent calls a site ("Amazon.com", "https://www.amazon.com/dp/1",
// "localhost:3000", "*") into the name its settings are kept under: the host in
// lower case without "www.", with its port when one is given.
func SiteName(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == EverySite {
		return s, nil
	}
	if !strings.Contains(s, "://") {
		s = "x://" + s
	}
	u, err := url.Parse(s)
	if err != nil || strings.TrimPrefix(u.Hostname(), "www.") == "" || strings.ContainsAny(u.Hostname(), "*? :") {
		return "", fmt.Errorf("%q is not a site: give a host like example.com or localhost:3000, or * for every site", s)
	}
	host := strings.TrimPrefix(u.Hostname(), "www.")
	if u.Port() != "" {
		host += ":" + u.Port()
	}
	return host, nil
}

// siteOfURL is the site a page's address is on, as For takes it: its host with
// the port when the address names one, or "" for an address with no host.
func siteOfURL(addr string) string {
	u, err := url.Parse(strings.TrimSpace(addr))
	if err != nil || u.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if u.Port() != "" {
		host += ":" + u.Port()
	}
	return host
}
