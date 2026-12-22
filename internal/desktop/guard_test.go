package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPauseStopsActingAndNotLooking(t *testing.T) {
	f, _, d := newDesk(false)
	var paused atomic.Bool
	d.Paused = paused.Load
	cs := connect(t, d)
	if res := call(t, cs, "mouse_down", map[string]any{"x": 10, "y": 10}); res.IsError {
		t.Fatal(textOf(res))
	}
	paused.Store(true)
	f.events = nil
	for name, args := range map[string]map[string]any{
		"click": {"x": 1, "y": 1}, "move": {"x": 1, "y": 1}, "scroll": {"x": 1, "y": 1, "direction": "down"},
		"drag": {"from_x": 1, "from_y": 1, "to_x": 5, "to_y": 5}, "mouse_down": {"x": 1, "y": 1},
		"type": {"text": "x"}, "key": {"keys": "Return"}, "launch": {"command": "true"},
		"click_element": {"ref": "e1"}, "set_text": {"ref": "e1", "text": "x"}, "set_value": {"ref": "e1", "value": 1},
		"scroll_to": {"ref": "e1"}, "focus_window": {"window": 7}, "close_window": {"window": 7}, "move_window": {"window": 7},
		"batch": {"actions": []any{map[string]any{"tool": "key", "args": map[string]any{"keys": "a"}}}},
	} {
		if res := call(t, cs, name, args); !res.IsError || !strings.Contains(textOf(res), "paused") {
			t.Errorf("%s while paused: %q, want it refused", name, textOf(res))
		}
	}
	if len(f.events) > 0 {
		t.Errorf("while paused: %q, want nothing", f.events)
	}
	if res := call(t, cs, "screenshot", nil); res.IsError {
		t.Errorf("screenshot while paused: %s", textOf(res))
	}
	// A button held when the pause came is let go where it is.
	if res := call(t, cs, "mouse_up", map[string]any{"x": 50, "y": 50}); res.IsError {
		t.Error(textOf(res))
	}
	if want := []string{"release left"}; !reflect.DeepEqual(f.events, want) {
		t.Errorf("mouse_up while paused: %q, want %q", f.events, want)
	}
	paused.Store(false)
	if res := call(t, cs, "click", map[string]any{"x": 1, "y": 1}); res.IsError {
		t.Errorf("after the pause: %s", textOf(res))
	}
}

// Every tool that is not marked as only reading must be stopped by a pause.
func TestEveryActingToolHasAnEffect(t *testing.T) {
	_, _, d := newDesk(false)
	d.Sites = &Sites{Path: filepath.Join(t.TempDir(), "sites.json")}
	d.ClipboardText, d.SetClipboardText = func() (string, error) { return "", nil }, func(string) error { return nil }
	for tool, err := range connect(t, d).Tools(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		if tool.Name == "batch" || tool.Name == "set_site_settings" { // its steps are; not on the desktop
			continue
		}
		readOnly := tool.Annotations != nil && tool.Annotations.ReadOnlyHint
		if readOnly == (effects[tool.Name] != reads) {
			t.Errorf("%s: read-only %v, effect %d", tool.Name, readOnly, effects[tool.Name])
		}
	}
}

// slowKeys types until its context ends.
type slowKeys struct{ Keyboard }

func (slowKeys) Strokes(ctx context.Context, _ []Stroke) error { <-ctx.Done(); return ctx.Err() }

func TestPauseStopsTypingUnderWay(t *testing.T) {
	var paused atomic.Bool
	d := &Desktop{Paused: paused.Load}
	k := gatedKeyboard{slowKeys{}, d.held}
	time.AfterFunc(20*time.Millisecond, func() { paused.Store(true) })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := k.Strokes(ctx, nil); !errors.Is(err, errPaused) {
		t.Errorf("Strokes = %v, want it stopped by the pause", err)
	}
}

func TestSetPaused(t *testing.T) {
	dir := t.TempDir()
	live := func() *Live {
		return &Live{Getenv: func(k string) string { return map[string]string{"XDG_RUNTIME_DIR": dir}[k] }}
	}
	for _, on := range []bool{false, true, true, false, false} {
		if err := live().SetPaused(on); err != nil {
			t.Fatal(err)
		}
		if got := live().Paused(); got != on {
			t.Errorf("Paused = %v, want %v", got, on)
		}
	}
}

func limitedDesk(t *testing.T, file string) (*fakeDesk, *fakeA11y, *Desktop) {
	f, a, d := newDesk(false)
	path := filepath.Join(t.TempDir(), "sites.json")
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	d.Sites = &Sites{Path: path}
	return f, a, d
}

func TestSiteLimits(t *testing.T) {
	f, a, d := limitedDesk(t, `{"limits": {"https://www.Bank.com/": "blocked", "mail.example": "read_only", "*": "read_only", "localhost:3000": "allowed"}}`)
	cs := connect(t, d)
	tools := map[string]map[string]any{
		"click": {"x": 1, "y": 1}, "key": {"keys": "Return"}, "click_element": {"ref": "e1"},
		"scroll": {"x": 1, "y": 1, "direction": "down"}, "screenshot": nil, "get_text": {"ref": "e1"}, "accessibility_tree": nil,
		"focus_window": {"window": 7},
	}
	for url, refused := range map[string]string{
		"https://online.bank.com/x": "click key click_element scroll screenshot get_text accessibility_tree",
		"https://mail.example/":     "click key click_element",
		"https://elsewhere.example": "click key click_element",
		"http://localhost:3000/":    "",
		"":                          "", // no web page
	} {
		a.url = url
		for name, args := range tools {
			f.events = nil
			res := call(t, cs, name, args)
			want := strings.Contains(" "+refused+" ", " "+name+" ")
			if res.IsError != want {
				t.Errorf("%s on %q: refused %v, want %v (%s)", name, url, res.IsError, want, textOf(res))
			}
			if want && len(f.events) > 0 {
				t.Errorf("%s on %q did %q", name, url, f.events)
			}
		}
	}

	// No screenshot of a blocked site, but the action it followed is not a failure.
	a.url = "https://bank.com"
	res := call(t, cs, "focus_window", map[string]any{"window": 7, "screenshot": true})
	if res.IsError || len(res.Content) != 2 || !strings.Contains(textOf(res), "No screenshot") {
		t.Errorf("focus_window with screenshot: %v %q", res.IsError, textOf(res))
	}

	// The agent's own setting leaves the limits as they are.
	if res := call(t, cs, "set_site_settings", map[string]any{"site": "bank.com", "as_human": true}); res.IsError {
		t.Fatal(textOf(res))
	}
	if l, _ := (&Sites{Path: d.Sites.Path}).Limit("bank.com"); l != Blocked {
		t.Errorf("after set_site_settings: bank.com is %s, want blocked", l)
	}
}

func TestUnreadableLimitsRefuseActing(t *testing.T) {
	f, _, d := limitedDesk(t, `{"limits": {"bank.com": "blokced"}}`)
	cs := connect(t, d)
	if res := call(t, cs, "click", map[string]any{"x": 1, "y": 1}); !res.IsError || len(f.events) > 0 {
		t.Errorf("click with limits that do not parse: %q, %q", textOf(res), f.events)
	}
}

func TestActionLog(t *testing.T) {
	_, a, d := newDesk(false)
	path := filepath.Join(t.TempDir(), "state", "actions.jsonl")
	d.Actions = &ActionLog{Path: path, Max: 1 << 20}
	a.url = "https://shop.example/basket?token=sesame"
	cs := connect(t, d)
	call(t, cs, "type", map[string]any{"text": "sesame"})
	call(t, cs, "screenshot", nil) // looks: not logged
	call(t, cs, "batch", map[string]any{"actions": []any{map[string]any{"tool": "key", "args": map[string]any{"keys": "Return"}}}})
	call(t, cs, "launch", map[string]any{"command": "TOKEN=sesame true", "wait_ms": 1})
	call(t, cs, "close_window", map[string]any{"window": 999})

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "sesame") || strings.Contains(string(b), "\"Calculator\"") {
		t.Errorf("the log holds what was typed, or a title:\n%s", b)
	}
	var got []string
	for sc := bufio.NewScanner(strings.NewReader(string(b))); sc.Scan(); {
		var x Action
		if err := json.Unmarshal(sc.Bytes(), &x); err != nil {
			t.Fatal(err)
		}
		got = append(got, x.Tool+" "+x.Site+" "+x.Result)
	}
	want := []string{"type shop.example ok", "key shop.example ok", "launch  ok", "close_window  failed"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("log = %q, want %q", got, want)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}
}

func TestActionLogIsBounded(t *testing.T) {
	l := &ActionLog{Path: filepath.Join(t.TempDir(), "a.jsonl"), Max: 200}
	for range 20 {
		if err := l.Add(Action{Tool: "click", Result: "ok"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{l.Path, l.Path + ".1"} {
		if fi, err := os.Stat(p); err != nil || fi.Size() > 400 {
			t.Errorf("%s: %v %v, want a small file", p, fi, err)
		}
	}
}

func TestLaunchLogHasNoCommandAndIsBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apps.log")
	if err := os.WriteFile(path, make([]byte, maxAppLog+1), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan string, 1)
	l := Launcher{Env: os.Environ(), LogPath: path, Exited: func(_ int, _ error, out string) { done <- out }}
	if _, err := l.Start("TOKEN=sesame; echo hello"); err != nil {
		t.Fatal(err)
	}
	if out := <-done; out != "hello" {
		t.Errorf("output = %q, want hello", out)
	}
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "sesame") || len(b) > 200 {
		t.Errorf("log of %d bytes: %.200q", len(b), b)
	}
}
