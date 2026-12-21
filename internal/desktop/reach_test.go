package desktop

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// tabbedDesk is a screen with window 7 behind window 8's tab, until sway is told
// to focus 7.
type tabbedDesk struct{ *fakeDesk }

func (f *tabbedDesk) Tree() (*Node, error) {
	f.mu.Lock()
	raised := false
	for _, e := range f.events {
		raised = raised || e == "sway [con_id=7] focus"
	}
	f.mu.Unlock()
	n, err := f.fakeDesk.Tree()
	for _, w := range n.Windows() {
		v := (w.ID == 7) == raised
		w.Visible, w.Node.Focused = &v, v
	}
	return n, err
}

const tabbedTree = `{"id":1,"type":"root","nodes":[{"id":3,"type":"output","name":"HEADLESS-1","nodes":[{"id":4,"type":"workspace","name":"1","nodes":[
 {"id":7,"type":"con","name":"Back","app_id":"back","pid":1,"rect":{"x":0,"y":0,"width":1280,"height":800}},
 {"id":8,"type":"con","name":"Front","app_id":"front","pid":2,"rect":{"x":0,"y":0,"width":1280,"height":800}}]}]}]}`

func TestAClickRaisesTheElementsWindowFirst(t *testing.T) {
	for _, human := range []bool{false, true} {
		for _, tool := range []string{"click_element", "set_text", "set_value"} {
			if !human && tool != "click_element" {
				continue // done over the accessibility bus, wherever the window is
			}
			f, a, d := humanDesk(false, human)
			f.tree = tabbedTree
			d.Sway = &tabbedDesk{f}
			a.bounds = Rect{X: 100, Y: 100, Width: 80, Height: 30}
			res := call(t, connect(t, d), tool, map[string]any{"click_element": map[string]any{"ref": "e1", "pointer": true},
				"set_text": map[string]any{"ref": "e1", "text": "hello"}, "set_value": map[string]any{"ref": "e1", "value": 50}}[tool].(map[string]any))
			if res.IsError || f.events[0] != "sway [con_id=7] focus" || count(f, "press left") != 1 {
				t.Errorf("%s, as a person %v = %q, events %q; want its window raised, then the click", tool, human, textOf(res), f.events)
			}
		}
	}
}

func TestAClickGoesNowhereElse(t *testing.T) {
	refused := func(what string, human bool, bounds Rect, tree, want string) {
		t.Helper()
		f, a, d := humanDesk(false, human)
		if tree != "" {
			f.tree = tree
		}
		a.bounds = bounds
		res := call(t, connect(t, d), "click_element", map[string]any{"ref": "e1", "pointer": true})
		if !res.IsError || count(f, "press left") != 0 || !strings.Contains(textOf(res), want) {
			t.Errorf("%s, as a person %v = %q, events %q; want a refusal saying %q", what, human, textOf(res), f.events, want)
		}
	}
	for _, human := range []bool{false, true} {
		refused("an element under a floating window", human, Rect{X: 450, Y: 350, Width: 40, Height: 20}, "", "under window 9")
		refused("an element on another screen", human, Rect{X: 100, Y: 100, Width: 40, Height: 20},
			strings.Replace(tabbedTree, "HEADLESS-1", "HEADLESS-2", 1), "move_window")
		refused("an element out of view", human, Rect{X: 100, Y: 5000, Width: 40, Height: 20}, "", "not in view")
	}

	// One the app can scroll to is clicked where it then is.
	f, a, d := newDesk(false)
	a.boundsFn = func() Rect { return Rect{X: 100, Y: 5000 - 4900*a.scrolledTo, Width: 40, Height: 20} }
	call(t, connect(t, d), "click_element", map[string]any{"ref": "e1", "pointer": true})
	if want := []string{"move 119 110", "move 120 110", "press left", "release left"}; !reflect.DeepEqual(f.events, want) {
		t.Errorf("events = %q, want %q", f.events, want)
	}
}

func TestTopAt(t *testing.T) {
	f, _, _ := newDesk(false)
	tree, _ := f.Tree()
	for _, tc := range []struct {
		x, y int
		want int64
	}{{100, 100, 7}, {700, 100, 8}, {450, 350, 9}, {650, 350, 9}} {
		if w := topAt(tree, tc.x, tc.y); w == nil || w.ID != tc.want {
			t.Errorf("topAt(%d,%d) = %v, want %d", tc.x, tc.y, w, tc.want)
		}
	}
	if w := topAt(tree, 2000, 100); w != nil {
		t.Errorf("topAt outside every window = %d", w.ID)
	}
}

func TestWaitForGoneIsSure(t *testing.T) {
	_, a, d := newDesk(false)
	cs := connect(t, d)
	a.findAfter = 1000 // matches nothing
	if got := textOf(call(t, cs, "wait_for", map[string]any{"name": "Loading", "gone": true})); !strings.Contains(got, "Gone") {
		t.Errorf("gone = %q", got)
	}
	// Its window closed: it went too.
	if res := call(t, cs, "wait_for", map[string]any{"name": "Loading", "gone": true, "window": 99}); res.IsError || !strings.Contains(textOf(res), "Gone") {
		t.Errorf("gone with its window = %q", textOf(res))
	}
	// Not found because the app did not answer is not gone.
	a.unsure = errors.New("window 7 is not answering")
	if res := call(t, cs, "wait_for", map[string]any{"name": "Loading", "gone": true, "timeout_ms": 300}); !res.IsError || !strings.Contains(textOf(res), "not answering") {
		t.Errorf("gone from an app that does not answer = %q", textOf(res))
	}
}

func TestAWindowWithNoTreeIsWaitedForOnce(t *testing.T) {
	a := &A11y{}
	due := a.treeDue(7)
	if left := time.Until(due); left <= 0 || left > frameWait {
		t.Errorf("a new window is given %s", left)
	}
	time.Sleep(5 * time.Millisecond)
	if again := a.treeDue(7); !again.Equal(due) {
		t.Errorf("looked at again, it is due %s later", again.Sub(due))
	}
}
