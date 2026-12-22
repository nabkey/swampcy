package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"slices"
	"sync"
	"time"
)

// Clipboard owns a seat's selection, the clipboard Ctrl+V pastes from, through
// wlroots' data-control protocol, which lets a client with no window set it. swampcy
// web puts a viewer's pasted text there and then presses Ctrl+V for them.
//
// A Wayland selection is an offer, not a copy: the text stays with the client that
// set it, and each app that pastes gets a pipe to read it from. So the selection
// lasts as long as this connection does, or until something else on the seat sets
// another.

const (
	// zwlr_data_control_manager_v1
	dcManagerCreateSource = 0
	dcManagerGetDevice    = 1
	// zwlr_data_control_device_v1
	dcDeviceSetSelection = 0
	dcDeviceDataOffer    = 0 // event
	dcDeviceSelection    = 1 // event
	dcDeviceFinished     = 2 // event
	// zwlr_data_control_source_v1
	dcSourceOffer     = 0
	dcSourceDestroy   = 1
	dcSourceSend      = 0 // event
	dcSourceCancelled = 1 // event
	// zwlr_data_control_offer_v1
	dcOfferReceive = 0
	dcOfferDestroy = 1
	dcOfferOffer   = 0 // event
)

// MaxClipboard bounds what Text reads from the selection's owner, in bytes.
const MaxClipboard = 1 << 20

// ownMimeType is offered along with the text of every selection swampcy sets, so that
// a Clipboard can tell an app's copy from one of swampcy's, its own or another's.
const ownMimeType = "application/x-swampcy"

// textMimeTypes are what a text selection is offered as: the MIME types GTK, Qt and
// Chromium ask for, and the X11 targets XWayland apps do.
var textMimeTypes = []string{"text/plain;charset=utf-8", "text/plain", "UTF8_STRING", "STRING", "TEXT"}

type Clipboard struct {
	w      *wlConn
	mgr    uint32
	device uint32

	mu  sync.Mutex
	err error // the device went away (finished)
	// The seat's selection as last announced: its offer object and the MIME types
	// it comes in. pending holds the types of offers announced but not yet named
	// as the selection.
	offer   uint32
	mimes   []string
	pending map[uint32][]string
	// copies counts the selections apps have made, those swampcy set left out;
	// copied is closed, and replaced, at each.
	copies uint64
	copied chan struct{}
}

// OpenClipboard connects to the session and takes a data-control device on the
// named seat (empty for the only one, or the first).
func OpenClipboard(s Session, seat string) (*Clipboard, error) {
	w, err := dialWayland(s.RuntimeDir, s.WaylandDisplay)
	if err != nil {
		return nil, err
	}
	c := &Clipboard{w: w, copied: make(chan struct{})}
	if err := c.open(seat); err != nil {
		w.Close()
		return nil, err
	}
	return c, nil
}

func (c *Clipboard) open(seat string) error {
	w := c.w
	seatID, err := w.bindNamed("wl_seat", seat, 1)
	if err != nil {
		return err
	}
	if c.mgr, err = w.bind("zwlr_data_control_manager_v1", 1); err != nil {
		return err
	}
	c.device = w.alloc()
	// The device tells this client about every selection on the seat, each as a new
	// offer object followed by its MIME types. The current one is kept for Text to
	// read; the one it replaces is destroyed, rather than left to pile up in the
	// compositor.
	c.pending = map[uint32][]string{}
	w.handle(c.device, func(op uint16, body []byte) {
		switch op {
		case dcDeviceDataOffer:
			if len(body) >= 4 {
				offer := binary.NativeEndian.Uint32(body)
				c.mu.Lock()
				c.pending[offer] = nil
				c.mu.Unlock()
				w.handle(offer, func(op uint16, body []byte) {
					if op == dcOfferOffer {
						mime, _ := wireString(body)
						c.mu.Lock()
						c.pending[offer] = append(c.pending[offer], mime)
						c.mu.Unlock()
					}
				})
			}
		case dcDeviceSelection:
			if len(body) >= 4 {
				offer := binary.NativeEndian.Uint32(body)
				c.mu.Lock()
				old := c.offer
				c.offer, c.mimes = offer, c.pending[offer]
				delete(c.pending, offer)
				if offer != 0 && !slices.Contains(c.mimes, ownMimeType) {
					c.copies++
					close(c.copied)
					c.copied = make(chan struct{})
				}
				// Destroyed under mu, which Text holds as it asks for an offer's text: a
				// request on a destroyed offer would end the connection.
				if old != 0 && old != offer {
					w.handle(old, nil)
					_ = w.send(old, dcOfferDestroy, nil)
				}
				c.mu.Unlock()
			}
		case dcDeviceFinished:
			c.mu.Lock()
			c.err = errors.New("clipboard: the compositor withdrew the data-control device")
			c.mu.Unlock()
		}
	})
	if err := w.send(c.mgr, dcManagerGetDevice, nil, c.device, seatID); err != nil {
		return err
	}
	return w.roundtrip()
}

// SetText makes text the seat's selection. It returns once the compositor has it,
// so a Ctrl+V sent afterwards pastes it.
func (c *Clipboard) SetText(text string) error {
	if err := c.Err(); err != nil {
		return err
	}
	w := c.w
	data := []byte(text)
	w.order.Lock()
	src := w.alloc()
	w.handle(src, func(op uint16, body []byte) {
		switch op {
		case dcSourceSend:
			// An app is pasting: write the text into the pipe it sent and close it.
			// Off the reading goroutine, since a reader that is slow to drain the
			// pipe would otherwise hold up every other event.
			if f := w.takeFD(); f != nil {
				go func() {
					_, _ = f.Write(data)
					f.Close()
				}()
			}
		case dcSourceCancelled:
			// Something else set the selection: this text is no longer offered.
			w.handle(src, nil)
			_ = w.send(src, dcSourceDestroy, nil)
		}
	})
	err := w.send(c.mgr, dcManagerCreateSource, nil, src)
	w.order.Unlock()
	if err != nil {
		return err
	}
	for _, m := range append(slices.Clone(textMimeTypes), ownMimeType) {
		if err := w.send(src, dcSourceOffer, nil, m); err != nil {
			return err
		}
	}
	if err := w.send(c.device, dcDeviceSetSelection, nil, src); err != nil {
		return err
	}
	return w.roundtrip()
}

// Copies is how many selections apps have made on the seat since the clipboard was
// opened, one there already included. WaitCopy waits for the next.
func (c *Clipboard) Copies() (uint64, error) {
	if err := c.w.roundtrip(); err != nil { // so every selection made by now is counted
		return 0, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.copies, nil
}

// WaitCopy waits until apps have made more than after selections, and returns how
// many they have.
func (c *Clipboard) WaitCopy(ctx context.Context, after uint64) (uint64, error) {
	for {
		if err := c.Err(); err != nil {
			return 0, err
		}
		c.mu.Lock()
		n, next := c.copies, c.copied
		c.mu.Unlock()
		if n > after {
			return n, nil
		}
		select {
		case <-next:
		case <-c.w.closed:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
}

// Text reads the seat's selection as text: what Ctrl+V would paste. It is empty
// when nothing is selected or the selection is not text.
func (c *Clipboard) Text() (string, error) {
	if err := c.Err(); err != nil {
		return "", err
	}
	if err := c.w.roundtrip(); err != nil { // so a selection just set has been announced
		return "", err
	}
	r, wr, err := os.Pipe()
	if err != nil {
		return "", err
	}
	defer r.Close()
	c.mu.Lock()
	mime := ""
	for _, m := range textMimeTypes {
		if c.offer != 0 && slices.Contains(c.mimes, m) {
			mime = m
			break
		}
	}
	if mime != "" {
		err = c.w.send(c.offer, dcOfferReceive, wr, mime)
	}
	c.mu.Unlock()
	wr.Close() // the owner holds the other copy, and closes it when it has written
	if mime == "" || err != nil {
		return "", err
	}
	if err := c.w.roundtrip(); err != nil {
		return "", err
	}
	_ = r.SetReadDeadline(time.Now().Add(3 * time.Second))
	data, err := io.ReadAll(io.LimitReader(r, MaxClipboard))
	if err != nil && len(data) == 0 {
		return "", errors.New("clipboard: the selection's owner sent nothing")
	}
	return string(data), nil
}

// Err is why the clipboard stopped working (the session or its device went away),
// or nil.
func (c *Clipboard) Err() error {
	if err := c.w.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Close gives up the selection along with the connection.
func (c *Clipboard) Close() { c.w.Close() }
