package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// What the owner can forbid: everything, for a while (a pause), and some sites,
// for good (limits in the site settings). Neither is a sandbox. An agent with a
// shell of its own runs as the same user, and can undo both; they are for one that
// goes wrong, or is led astray by a page, while it means to keep the rules.

// errPaused is what a tool that acts says while the owner has paused the agents.
var errPaused = errors.New("refused: the owner has paused the agents on this desktop. Looking still works. Do not try to get around it: wait, or ask the owner")

// errLimited is in every refusal for a site's limit.
var errLimited = errors.New("the owner's site settings do not allow it, and only the owner can change that")

// pauseFile is there while the agents are paused.
func (l *Live) pauseFile() string {
	dir := l.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = filepath.Join("/run/user", strconv.Itoa(os.Getuid()))
	}
	return filepath.Join(dir, "swampcy", "paused")
}

// Paused reports whether the owner has paused the agents, on every seat. When it
// cannot be told, they are.
func (l *Live) Paused() bool {
	_, err := os.Stat(l.pauseFile())
	return !errors.Is(err, os.ErrNotExist)
}

// SetPaused pauses the agents or lets them go on. It lasts until it is undone, or
// the user's runtime directory goes, at log-out or restart.
func (l *Live) SetPaused(on bool) error {
	p := l.pauseFile()
	if !on {
		if err := os.Remove(p); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, nil, 0o600)
}

func (d *Desktop) held() error {
	if d.Paused != nil && d.Paused() {
		return errPaused
	}
	return nil
}

// gate puts the pause between the tools and what they act through, so that it also
// stops a tool that is under way or was waiting its turn. Letting go of a button or
// a modifier is never stopped.
func (d *Desktop) gate() {
	if d.Paused == nil {
		return
	}
	if _, done := d.Pointer.(gatedPointer); done {
		return
	}
	d.Sway, d.Pointer, d.Keyboard = gatedSway{d.Sway, d.held}, gatedPointer{d.Pointer, d.held}, gatedKeyboard{d.Keyboard, d.held}
	if d.A11y != nil {
		d.A11y = gatedA11y{d.A11y, d.held}
	}
}

type gatedSway struct {
	Compositor
	held func() error
}

func (g gatedSway) Command(c string) error {
	if err := g.held(); err != nil {
		return err
	}
	return g.Compositor.Command(c)
}

type gatedPointer struct {
	Pointer
	held func() error
}

func (g gatedPointer) MoveTo(x, y int) error {
	if err := g.held(); err != nil {
		return err
	}
	return g.Pointer.MoveTo(x, y)
}

func (g gatedPointer) Press(button string) error {
	if err := g.held(); err != nil {
		return err
	}
	return g.Pointer.Press(button)
}

func (g gatedPointer) Scroll(direction string, clicks int) error {
	if err := g.held(); err != nil {
		return err
	}
	return g.Pointer.Scroll(direction, clicks)
}

type gatedKeyboard struct {
	Keyboard
	held func() error
}

func (g gatedKeyboard) Type(ctx context.Context, text string) error {
	if err := g.held(); err != nil {
		return err
	}
	return g.Keyboard.Type(ctx, text)
}

func (g gatedKeyboard) Keys(ctx context.Context, combos []Combo) error {
	if err := g.held(); err != nil {
		return err
	}
	return g.Keyboard.Keys(ctx, combos)
}

// pausePoll is how often a pause is looked for while strokes are being typed,
// which at a person's pace can take a minute.
const pausePoll = 100 * time.Millisecond

func (g gatedKeyboard) Strokes(ctx context.Context, strokes []Stroke) error {
	if err := g.held(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		t := time.NewTicker(pausePoll)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := g.held(); err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	err := g.Keyboard.Strokes(ctx, strokes)
	if err != nil && errors.Is(context.Cause(ctx), errPaused) {
		return errPaused
	}
	return err
}

func (g gatedKeyboard) HoldMods(ctx context.Context, mods []string, down bool) error {
	if down {
		if err := g.held(); err != nil {
			return err
		}
	}
	return g.Keyboard.HoldMods(ctx, mods, down)
}

func (g gatedKeyboard) HoldKey(ctx context.Context, c Combo, d time.Duration) error {
	if err := g.held(); err != nil {
		return err
	}
	return g.Keyboard.HoldKey(ctx, c, d)
}

type gatedA11y struct {
	Accessibility
	held func() error
}

func (g gatedA11y) Activate(ctx context.Context, ref, action string) (string, error) {
	if err := g.held(); err != nil {
		return "", err
	}
	return g.Accessibility.Activate(ctx, ref, action)
}

func (g gatedA11y) SetText(ctx context.Context, ref, text string) error {
	if err := g.held(); err != nil {
		return err
	}
	return g.Accessibility.SetText(ctx, ref, text)
}

func (g gatedA11y) ScrollTo(ctx context.Context, ref string) error {
	if err := g.held(); err != nil {
		return err
	}
	return g.Accessibility.ScrollTo(ctx, ref)
}

func (g gatedA11y) SetValue(ctx context.Context, ref string, v float64) (string, error) {
	if err := g.held(); err != nil {
		return "", err
	}
	return g.Accessibility.SetValue(ctx, ref, v)
}

// effect is what a tool does to the window it is aimed at.
type effect int

const (
	reads   effect = iota // nothing
	looks                 // moves about in it, as reading does: scrolling, hovering
	presses               // anything else
	manages               // acts on the window, or on none, and not on what it shows
)

// effects are the tools that do more than read. A tool that acts must be here, to
// be stopped by a pause, kept from limited sites and put in the action log.
var effects = map[string]effect{
	"move": looks, "scroll": looks, "scroll_to": looks,
	"click": presses, "drag": presses, "mouse_down": presses, "mouse_up": presses, "type": presses, "key": presses,
	"click_element": presses, "set_text": presses, "set_value": presses,
	"focus_window": manages, "move_window": manages, "close_window": manages, "launch": manages, "clipboard_set": manages,
}

// targets are the windows a call's input would go to, as far as its arguments say.
func (d *Desktop) targets(in any) []*Window {
	at := func(points ...[2]int) (ws []*Window) {
		g, err := d.geometry()
		if err != nil {
			return nil
		}
		for _, p := range points {
			if x, y, err := g.ToLayout(p[0], p[1]); err == nil {
				if tree, err := d.Sway.Tree(); err == nil {
					ws = append(ws, topAt(tree, x, y))
				}
			}
		}
		return ws
	}
	byID := func(id int64) []*Window {
		tree, err := d.Sway.Tree()
		if err != nil {
			return nil
		}
		return []*Window{tree.Find(id)}
	}
	byRef := func(ref string) []*Window {
		if d.A11y == nil {
			return nil
		}
		return []*Window{d.windowOf(ref)}
	}
	var ws []*Window
	switch in := in.(type) {
	case clickArgs:
		ws = at([2]int{in.X, in.Y})
	case pointArgs:
		ws = at([2]int{in.X, in.Y})
	case scrollArgs:
		ws = at([2]int{in.X, in.Y})
	case dragArgs:
		ws = at([2]int{in.FromX, in.FromY}, [2]int{in.ToX, in.ToY})
	case buttonAtArgs:
		if in.X != nil && in.Y != nil {
			ws = at([2]int{*in.X, *in.Y})
		}
	case buttonUpArgs:
		if in.X != nil && in.Y != nil {
			ws = at([2]int{*in.X, *in.Y})
		}
	case elementArgs:
		ws = byRef(in.Ref)
	case setTextArgs:
		ws = byRef(in.Ref)
	case refAfterArgs:
		ws = byRef(in.Ref)
	case valueArgs:
		ws = byRef(in.Ref)
	case windowArgs:
		ws = byID(in.Window)
	case moveArgs:
		ws = byID(in.Window)
	case typeArgs, keyArgs:
		if tree, err := d.Sway.Tree(); err == nil {
			ws = []*Window{tree.FocusedWindow()}
		}
	}
	out := ws[:0]
	for _, w := range ws {
		if w != nil {
			out = append(out, w)
		}
	}
	return out
}

// admit returns an error when a tool that acts may not: the agents are paused, or
// a window it is aimed at shows a site whose limit forbids it.
func (d *Desktop) admit(ctx context.Context, e effect, ws []*Window) error {
	if err := d.held(); err != nil {
		return err
	}
	if e == manages {
		return nil // how an agent gets away from a page it may not use
	}
	for _, w := range ws {
		if err := d.allowed(ctx, w, e); err != nil {
			return err
		}
	}
	return nil
}

// allowed returns an error when the site w shows has a limit that forbids e there.
func (d *Desktop) allowed(ctx context.Context, w *Window, e effect) error {
	if d.Sites == nil || w == nil {
		return nil
	}
	any, err := d.Sites.Limited()
	if err != nil {
		return fmt.Errorf("refused, as which sites are limited cannot be told: %w", err)
	}
	if !any {
		return nil
	}
	// Asked afresh: a page may have changed under the same title.
	site := d.siteNow(ctx, w)
	limit, rule := d.Sites.Limit(site)
	if limit == Blocked || (limit == ReadOnly && e == presses) {
		return fmt.Errorf("refused: window %d shows %s, which is %s (set for %s): %w", w.ID, site, limit, rule, errLimited)
	}
	return nil
}

// seeable returns an error when this screen shows a blocked site.
func (d *Desktop) seeable(ctx context.Context) error {
	if d.Sites == nil {
		return nil
	}
	if any, err := d.Sites.Limited(); err == nil && !any {
		return nil
	}
	g, err := d.geometry()
	if err != nil {
		return err
	}
	tree, err := d.Sway.Tree()
	if err != nil {
		return err
	}
	for _, w := range tree.Windows() {
		if (w.Visible != nil && !*w.Visible) || (w.Output != "" && g.Output != "" && w.Output != g.Output) {
			continue
		}
		if err := d.allowed(ctx, &w, reads); err != nil {
			return fmt.Errorf("%w. focus_window, close_window or launch brings something else to the front", err)
		}
	}
	return nil
}
