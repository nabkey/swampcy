package desktop

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

const tsv = "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\n" +
	"4\t1\t1\t1\t1\t0\t250\t500\t400\t50\t-1\t\n" +
	"5\t1\t1\t1\t1\t1\t250\t500\t100\t50\t96.5\tSave\n" +
	"5\t1\t1\t1\t1\t2\t375\t500\t150\t50\t91\tchanges?\n" +
	"5\t1\t2\t1\t1\t1\t1000\t500\t100\t50\t95\tSave\n" +
	"5\t1\t3\t1\t1\t1\t10\t10\t9\t9\t12\t~|\n"

func TestPhrases(t *testing.T) {
	words := parseTSV(tsv)
	if len(words) != 3 {
		t.Fatalf("words = %+v, want three: the last row is too unsure to be one", words)
	}
	for want, texts := range map[string][]string{
		"":              {"Save changes?", "Save"},
		"save":          {"Save", "Save"},
		"SAVE  changes": {"Save changes?"}, // whole words, however it is spaced
		"ave ch":        {"Save changes?"},
		"changes? save": nil, // on two lines
	} {
		var got []string
		for _, p := range phrases(words, want) {
			got = append(got, p.text)
		}
		if !reflect.DeepEqual(got, texts) {
			t.Errorf("phrases(%q) = %q, want %q", want, got, texts)
		}
	}
	if got, want := phrases(words, "save changes")[0].rect, (Rect{X: 250, Y: 500, Width: 275, Height: 50}); got != want {
		t.Errorf("rect = %+v, want %+v", got, want)
	}
}

func TestFindText(t *testing.T) {
	f, _, d := newDesk(false)
	d.ReadText = func(context.Context, []byte) ([]Word, error) { return parseTSV(tsv), nil }
	cs := connect(t, d)
	// Read at 2.5 times the size: the places come back in screenshot pixels.
	if got := textOf(call(t, cs, "find_text", map[string]any{"text": "changes"})); got != "\"changes?\" (150,200 60x20) centre 180,210\n" {
		t.Errorf("find_text = %q", got)
	}
	// In part of the screen, they still count from the whole one's corner.
	if got := textOf(call(t, cs, "find_text", map[string]any{"text": "changes", "x": 100, "y": 50, "width": 600, "height": 400})); !strings.Contains(got, "(250,250 60x20)") {
		t.Errorf("find_text in a region = %q", got)
	}
	if want := "&{0 0 1280 800} 2.50"; f.shots[0] != want {
		t.Errorf("captured %q, want %q", f.shots[0], want)
	}
	if got := textOf(call(t, cs, "find_text", map[string]any{"text": "Cancel"})); !strings.Contains(got, "was not read") {
		t.Errorf("no match = %q", got)
	}
	if res := call(t, cs, "find_text", map[string]any{"x": 5}); !res.IsError {
		t.Errorf("half a region = %q", textOf(res))
	}
	for lang, ok := range map[string]bool{"eng": true, "eng+chi_sim": true, "": false, "--help": false, "eng+": false, "../x": false} {
		if OCRLang.MatchString(lang) != ok {
			t.Errorf("OCRLang takes %q: %v", lang, !ok)
		}
	}
}
