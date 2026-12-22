package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestReportNamesNobody(t *testing.T) {
	var b strings.Builder
	r := &report{out: &b, home: "/home/someone"}
	r.warn("could not open /home/someone/.config/x:\n  no")
	r.fail("x")
	if got, want := b.String(), "warn  could not open ~/.config/x: no\nFAIL  x\n"; got != want || r.failed != 1 {
		t.Errorf("report = %q with %d failures, want %q with 1", got, r.failed, want)
	}
}

func TestDoctorPrograms(t *testing.T) {
	for _, tc := range []struct {
		have   []string
		failed int
		want   string
	}{
		{[]string{"grim", "ffmpeg", "tesseract"}, 0, "replays, with ffmpeg"},
		{[]string{"grim"}, 0, "no find_text"},
		{nil, 1, "FAIL  grim"},
	} {
		var b strings.Builder
		r := &report{out: &b}
		r.programs(func(name string) (string, error) {
			if slices.Contains(tc.have, name) {
				return "/usr/bin/" + name, nil
			}
			return "", errors.New("not found")
		})
		if r.failed != tc.failed || !strings.Contains(b.String(), tc.want) {
			t.Errorf("with %q: %d failures and\n%swant %d and %q", tc.have, r.failed, b.String(), tc.failed, tc.want)
		}
	}
}
