package desktop

import (
	"reflect"
	"testing"
)

func TestParseKeys(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []Combo
	}{
		{"Return", []Combo{{Key: "Return"}}},
		{"enter", []Combo{{Key: "Return"}}},
		{"ctrl+s", []Combo{{Mods: []string{"ctrl"}, Key: "s"}}},
		{"Ctrl+Shift+T", []Combo{{Mods: []string{"ctrl", "shift"}, Key: "t"}}},
		{"super+Return", []Combo{{Mods: []string{"logo"}, Key: "Return"}}},
		{"alt+F4", []Combo{{Mods: []string{"alt"}, Key: "F4"}}},
		{"f12", []Combo{{Key: "F12"}}},
		{"Down Down Return", []Combo{{Key: "Down"}, {Key: "Down"}, {Key: "Return"}}},
		{"ctrl+-", []Combo{{Mods: []string{"ctrl"}, Key: "minus"}}},
		{"ctrl++", []Combo{{Mods: []string{"ctrl"}, Key: "plus"}}},
		{"+", []Combo{{Key: "plus"}}},
		{"XF86AudioPlay", []Combo{{Key: "XF86AudioPlay"}}},
		{"?", []Combo{{Key: "question"}}},
		{"ctrl+?", []Combo{{Mods: []string{"ctrl"}, Key: "question"}}},
		{"! @ # * :", []Combo{{Key: "exclam"}, {Key: "at"}, {Key: "numbersign"}, {Key: "asterisk"}, {Key: "colon"}}},
		{"A", []Combo{{Key: "A"}}},
		{"ctrl+A", []Combo{{Mods: []string{"ctrl"}, Key: "a"}}},
		{"é ctrl+É", []Combo{{Key: "U00E9"}, {Mods: []string{"ctrl"}, Key: "U00E9"}}},
		{"pagedown", []Combo{{Key: "Page_Down"}}},
	} {
		got, err := ParseKeys(tc.in)
		if err != nil {
			t.Errorf("ParseKeys(%q): %v", tc.in, err)
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("ParseKeys(%q) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
	for _, bad := range []string{"", "   ", "hyper+a", "ctrl+", "ctrl++a+", "\x07"} {
		if got, err := ParseKeys(bad); err == nil {
			t.Errorf("ParseKeys(%q) = %+v, want an error", bad, got)
		}
	}
}
