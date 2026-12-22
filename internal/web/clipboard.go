package web

import (
	"context"
	"errors"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/nabkey/swampcy/internal/desktop"
)

// The clipboard, both ways: a viewer's text pasted on the desktop, and what they
// copy there sent back. The owner's desktop has two clipboards underneath, since a
// single-seat app is on the agents' seat and every other app on the owner's; what
// the owner copies in one is carried to the other, and what the agents copy is not.

// How a copy message asks for the desktop's text.
const (
	copyThere = 0 // what is on the clipboard already
	copyPress = 1 // press the app's copy shortcut, and send what it copies
	// Press what the viewer did, and send what it copies, if anything: Ctrl+C is not
	// always a copy.
	copyCtrlC      = 2
	copyCtrlShiftC = 3
	copyCut        = 4 // Ctrl+X
)

// copyWait is how long an app has to copy after its shortcut is pressed.
const copyWait = 1500 * time.Millisecond

// evdev keycodes for the shortcuts copying and pasting press.
const (
	keyLeftCtrl  = 29
	keyLeftShift = 42
	keyX         = 45
	keyC         = 46
	keyV         = 47
)

// terminals matches the app IDs of terminals, where Ctrl+C interrupts the program
// running and Ctrl+Shift+C copies.
var terminals = regexp.MustCompile(`(?i)^(foot|footclient|kitty|alacritty|com\.mitchellh\.ghostty|org\.wezfurlong\.wezterm|org\.kde\.konsole|org\.gnome\.(terminal|ptyxis|console)|gnome-terminal.*|xfce4-terminal|com\.gexperts\.tilix|terminator|rio)$`)

// selection is a seat's clipboard as a copy reads it: *desktop.Clipboard.
type selection interface {
	Copies() (uint64, error)
	WaitCopy(ctx context.Context, after uint64) (uint64, error)
	Text() (string, error)
}

// clip is the clipboard of the owner's seat, or with first of the first seat,
// opened on first use and again if the session went away. Without the owner's seat
// (sway not yet restarted with it), the first seat's is used, as for input.
func (s *Server) clip(sess desktop.Session, first bool) (*desktop.Clipboard, error) {
	s.clipMu.Lock()
	defer s.clipMu.Unlock()
	c := s.clips[first]
	if c != nil && c.Err() == nil {
		return c, nil
	}
	if c != nil {
		c.Close()
	}
	seat, oneSeat := "", false
	if !first {
		seat = s.opt.Seat
		oneSeat = seat == "" || seat == firstSeat
	}
	c, err := desktop.OpenClipboard(sess, seat)
	if err != nil && seat != "" {
		c, err = desktop.OpenClipboard(sess, "")
		oneSeat = true
	}
	if err != nil {
		return nil, err
	}
	copies, err := c.Copies()
	if err != nil {
		c.Close()
		return nil, err
	}
	if !first {
		s.oneSeat = oneSeat
	}
	if s.clips == nil {
		s.clips = map[bool]*desktop.Clipboard{}
	}
	s.clips[first] = c
	go s.watch(c, first, copies)
	return c, nil
}

// openClips opens the clipboards a session uses, so that what its viewer copies is
// noticed from the start.
func (s *Server) openClips(sess desktop.Session, both bool) {
	_, err := s.clip(sess, false)
	if err == nil && both {
		_, err = s.clip(sess, true)
	}
	if err != nil {
		s.log().Warn("clipboard", "err", err)
	}
}

// watch follows the copies apps make on one seat, for the clipboard's life. For the
// owner's, it tells the page, and carries the text to the owner's other seat.
func (s *Server) watch(c *desktop.Clipboard, first bool, copies uint64) {
	for {
		var err error
		if copies, err = c.WaitCopy(context.Background(), copies); err != nil {
			return
		}
		s.mu.Lock()
		se := s.current
		s.mu.Unlock()
		s.clipMu.Lock()
		oneSeat := s.oneSeat
		own := s.clips[false]
		s.clipMu.Unlock()
		// On the owner's seat only the owner copies. On the first seat the agents do
		// too, and it is the owner while they use an app there.
		if (first || oneSeat) && (se == nil || !se.using(oneSeat)) {
			s.clipMu.Lock()
			s.theirs = true
			s.clipMu.Unlock()
			continue
		}
		if se != nil && se.send != nil {
			se.send(message{Type: "copied"})
		}
		if oneSeat {
			continue
		}
		text, err := c.Text()
		if err != nil || len(text) >= desktop.MaxClipboard {
			text = ""
		}
		s.ownersText(text, first)
		if first && text != "" && own != nil {
			_ = own.SetText(text)
		}
	}
}

// ownersText notes the text the owner last copied or pasted ("" for something else),
// and whether the first seat's clipboard has it.
func (s *Server) ownersText(text string, onFirst bool) {
	s.clipMu.Lock()
	defer s.clipMu.Unlock()
	s.last, s.behind = text, !onFirst && text != ""
	if onFirst {
		s.theirs = false
	}
}

// carry puts the owner's last text on the first seat's clipboard if it has yet to get
// it, or, when they are pasting, if an agent has copied something there since. Called
// with routeMu held.
func (se *session) carry(pasting bool) {
	s := se.s
	s.clipMu.Lock()
	text, due := s.last, s.behind || pasting && s.theirs
	if due {
		s.behind, s.theirs = false, false
	}
	s.clipMu.Unlock()
	if !due || text == "" || se.route == nil {
		return
	}
	if err := se.setClipboard(true, text); err != nil {
		s.log().Warn("carrying the clipboard over", "err", err)
	}
}

// using says whether the viewer is using the first seat now: seat0's focus is lent
// to an app of theirs, or, with one seat for everyone, their last press was a moment
// ago.
func (se *session) using(oneSeat bool) bool {
	if oneSeat {
		return time.Since(time.UnixMilli(se.lastInput.Load())) < lendIdle
	}
	se.routeMu.Lock()
	defer se.routeMu.Unlock()
	return se.route != nil && se.route.lent != 0
}

// noteInput notes a press, and before one on the first seat puts the owner's last
// copy on its clipboard, for the app there to paste. Called with routeMu held.
func (se *session) noteInput(first bool) {
	se.lastInput.Store(time.Now().UnixMilli())
	if first {
		se.carry(false)
	}
}

// setClipboard makes text the selection of the owner's seat, or with first of the
// first seat.
func (se *session) setClipboard(first bool, text string) error {
	if se.clipboard != nil {
		return se.clipboard(first, text)
	}
	c, err := se.s.clip(se.sess, first)
	if err != nil {
		return err
	}
	return c.SetText(text)
}

// window is the window that keys go to on the owner's seat, or with first on the first
// seat; nil when it is not known. Called with routeMu held.
func (se *session) window(first bool) *desktop.Window {
	var seats func() ([]desktop.Seat, error)
	var tree func() (*desktop.Node, error)
	switch {
	case se.route != nil:
		seats, tree = se.route.seats, se.route.tree
	case se.s.live != nil:
		seats, tree = se.s.live.Seats, se.s.live.Tree
	default:
		return nil
	}
	t, err := tree()
	if err != nil {
		return nil
	}
	if first && se.route != nil {
		return t.Find(se.route.keysTo)
	}
	ss, err := seats()
	if err != nil {
		return nil
	}
	focus := map[string]int64{}
	for _, s := range ss {
		focus[s.Name] = s.Focus
	}
	id, ok := focus[se.s.opt.Seat]
	if !ok {
		id = focus[firstSeat]
	}
	return t.Find(id)
}

// shortcutSeat says which seat a copy or paste shortcut goes through, and whether to a
// terminal. It is the first, its focus lent as for a single-seat app, for every app but
// terminals: GTK's one clipboard is the first seat's, whichever seat the keys come from,
// and sway takes no selection from an app that seat has no focus on. Terminals serve
// each seat its own. Called with routeMu held.
func (se *session) shortcutSeat() (first, terminal bool) {
	first = se.route != nil && se.route.keyboard()
	w := se.window(first)
	terminal = w != nil && terminals.MatchString(w.App())
	if se.route != nil && !first && w != nil && !terminal {
		se.route.lend(w.ID, true)
		se.route.lastUse = time.Now()
		first = true
	}
	se.noteInput(first)
	return first, terminal
}

// chord presses and releases key with Ctrl, and Shift too if asked.
func chord(in inputs, key uint32, shift bool) error {
	held := []uint32{keyLeftCtrl}
	if shift {
		held = append(held, keyLeftShift)
	}
	for _, k := range held {
		if err := in.Key(k, true); err != nil {
			return err
		}
	}
	err := errors.Join(in.Key(key, true), in.Key(key, false))
	for i := len(held) - 1; i >= 0; i-- {
		err = errors.Join(err, in.Key(held[i], false))
	}
	return err
}

// paste makes text the selection of the seat the paste shortcut goes through, then
// presses it there, so the app pastes it as it would any clipboard, newlines and all:
// Ctrl+V, with Shift when shift says, or when it is nil and the app is a terminal. With no
// text, the app pastes what the owner copied last. When the selection cannot be set
// nothing is pressed, since the app would paste whatever was there before. Called with
// routeMu held.
func (se *session) paste(shift *bool, text []byte) error {
	if !utf8.Valid(text) {
		return nil
	}
	first, terminal := se.shortcutSeat()
	if len(text) > 0 {
		if err := se.setClipboard(first, string(text)); err != nil {
			return err
		}
		se.s.ownersText(string(text), first)
	} else if first {
		se.carry(true)
	}
	in := se.device(first)
	if in == nil {
		return nil
	}
	if shift != nil {
		terminal = *shift
	}
	return chord(in, keyV, terminal)
}

// copy sends the page the text of the owner's clipboard, how saying what is copied
// first. The answer carries the page's id, and comes from another goroutine, since an app
// may take a while. A new copy drops the one before. Called with routeMu held.
func (se *session) copy(how byte, id int64) {
	first, terminal := se.route != nil && se.route.keysTo != 0, false
	if how != copyThere {
		first, terminal = se.shortcutSeat()
	}
	ctx, cancel := context.WithTimeout(se.ctx, copyWait)
	se.copyMu.Lock()
	if se.cancelCopy != nil {
		se.cancelCopy()
	}
	se.cancelCopy = cancel
	se.copyMu.Unlock()

	answer := func(text, problem string) {
		if se.send != nil {
			se.send(message{Type: "clipboard", ID: id, Text: text, Message: problem})
		}
	}
	open := se.selection
	if open == nil {
		open = func(first bool) (selection, error) { return se.s.clip(se.sess, first) }
	}
	sel, err := open(first)
	var before uint64
	if err == nil && how != copyThere {
		before, err = sel.Copies()
	}
	// The shortcut is pressed even with no clipboard to read: the app still copies.
	if how != copyThere {
		if in := se.device(first); in != nil {
			key, shift := uint32(keyC), how == copyCtrlShiftC || how == copyPress && terminal
			if how == copyCut {
				key = keyX
			}
			if kerr := chord(in, key, shift); err == nil {
				err = kerr
			}
		}
	}
	if err != nil {
		cancel()
		se.s.log().Warn("copy", "err", err)
		go answer("", "could not read the desktop's clipboard")
		return
	}
	other := se.route != nil // another clipboard of the owner's to look on
	go func() {
		defer cancel()
		if how != copyThere {
			switch _, err := sel.WaitCopy(ctx, before); {
			case errors.Is(err, context.Canceled):
				return
			case err != nil && how != copyPress:
				answer("", "")
				return
			case err != nil:
				answer("", "nothing was copied")
				return
			}
		}
		text, err := sel.Text()
		if text == "" && how == copyThere && other {
			if sel, oerr := open(!first); oerr == nil {
				text, err = sel.Text()
			}
		}
		switch {
		case err != nil:
			se.s.log().Warn("copy", "err", err)
			answer("", "could not read the desktop's clipboard")
		case len(text) >= desktop.MaxClipboard:
			answer("", "too much to copy: 1 MB or more")
		case text == "" && how == copyThere:
			answer("", "the desktop's clipboard has no text")
		case text == "":
			answer("", "what was copied is not text")
		default:
			answer(text, "")
		}
	}()
}
