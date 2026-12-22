package desktop

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Action is one line of the action log: that a tool acted, where, and how it went.
// It has no arguments, window titles or error texts, any of which may hold what was
// typed or read.
type Action struct {
	Time   time.Time `json:"time"`
	PID    int       `json:"pid"` // the swampcy that did it, one for each agent session
	Tool   string    `json:"tool"`
	Window int64     `json:"window,omitempty"`
	App    string    `json:"app,omitempty"`
	Site   string    `json:"site,omitempty"`
	Result string    `json:"result"` // "ok", "failed" or "refused"
	MS     int64     `json:"ms"`
}

// ActionLog is a file of actions, one JSON object a line, that every swampcy of
// the user adds to. Past Max bytes it is renamed to end in .1, over the last one.
type ActionLog struct {
	Path string
	Max  int64
}

// Add appends an action.
func (l *ActionLog) Add(a Action) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(l.Path), 0o700); err != nil {
		return err
	}
	// One lock for all, so that two do not both rename the file.
	lock, err := os.OpenFile(l.Path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	if fi, err := os.Stat(l.Path); err == nil && l.Max > 0 && fi.Size() >= l.Max {
		if err := os.Rename(l.Path, l.Path+".1"); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(l.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return errors.Join(err, f.Close())
}

func resultOf(refused bool, err error) string {
	switch {
	case refused, errors.Is(err, errPaused), errors.Is(err, errLimited):
		return "refused"
	case err != nil:
		return "failed"
	}
	return "ok"
}
