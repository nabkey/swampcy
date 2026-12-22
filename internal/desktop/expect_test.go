package desktop

import (
	"strings"
	"testing"
)

func TestExpectWindow(t *testing.T) {
	// Window 7 has focus, on the left; 8 is on the right; 9 floats over both.
	for _, human := range []bool{false, true} {
		for _, tc := range []struct {
			tool string
			args map[string]any
			gets int
		}{
			{"click", map[string]any{"x": 100, "y": 100}, 7},
			{"click", map[string]any{"x": 450, "y": 350}, 9},
			{"scroll", map[string]any{"x": 700, "y": 100, "direction": "down"}, 8},
			{"mouse_down", map[string]any{"x": 700, "y": 100}, 8},
			{"drag", map[string]any{"from_x": 100, "from_y": 100, "to_x": 700, "to_y": 100}, 7},
			{"type", map[string]any{"text": "hi"}, 7},
			{"key", map[string]any{"keys": "ctrl+w"}, 7},
			{"key", map[string]any{"keys": "Down", "hold_ms": 10}, 7},
		} {
			for _, id := range []int{7, 8, 9} {
				f, _, d := humanDesk(false, human)
				tc.args["expect_window"] = id
				res := call(t, connect(t, d), tc.tool, tc.args)
				_, did := moves(f.events)
				if id == tc.gets && (res.IsError || len(did) == 0) {
					t.Errorf("%s %v, as a person %v = %q; want it done", tc.tool, tc.args, human, textOf(res))
				}
				if id != tc.gets && (!res.IsError || len(did) != 0 || !strings.Contains(textOf(res), "expected window")) {
					t.Errorf("%s %v, as a person %v = %q, did %q; want it refused", tc.tool, tc.args, human, textOf(res), did)
				}
			}
		}
	}
}
