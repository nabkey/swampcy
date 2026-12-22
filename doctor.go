package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/nabkey/swampcy/internal/codec"
	"github.com/nabkey/swampcy/internal/desktop"
	"github.com/nabkey/swampcy/internal/web"
)

// report prints what `swampcy doctor` finds, a line each. It is made to be pasted
// into a bug report, so nothing in it says whose machine it is: the home directory
// is written ~, and no address, login, host name or window title is printed.
type report struct {
	out    io.Writer
	home   string
	failed int
}

func (r *report) line(mark, format string, args ...any) {
	s := strings.Join(strings.Fields(fmt.Sprintf(format, args...)), " ")
	if r.home != "" && r.home != "/" {
		s = strings.ReplaceAll(s, r.home, "~")
	}
	fmt.Fprintf(r.out, "%-5s %s\n", mark, s)
}
func (r *report) ok(format string, args ...any)   { r.line("ok", format, args...) }
func (r *report) warn(format string, args ...any) { r.line("warn", format, args...) }
func (r *report) fail(format string, args ...any) { r.line("FAIL", format, args...); r.failed++ }

// protocols are the Wayland globals swampcy needs, the least version that will do,
// and what for.
var protocols = []struct {
	name    string
	version uint32
	use     string
}{
	{"zwlr_virtual_pointer_manager_v1", 2, "the pointer"},
	{"zwp_virtual_keyboard_manager_v1", 1, "the keyboard"},
	{"zwlr_screencopy_manager_v1", 2, "seeing the screen"},
	{"zwlr_data_control_manager_v1", 1, "the clipboard"},
}

// runDoctor is `swampcy doctor`: it checks what swampcy needs and says what is
// missing. It only looks. In particular it makes no pointer or keyboard, since a
// keyboard that comes and goes leaves the seat without one, which crashes Chrome.
func runDoctor(args []string) int {
	fs := flag.NewFlagSet("swampcy doctor", flag.ExitOnError)
	output := fs.String("output", "", "the output swampcy is run with (default the one at the layout's top left)")
	seat := fs.String("seat", "seat0", "the seat swampcy is run with")
	_ = fs.Parse(args)
	home, _ := os.UserHomeDir()
	r := &report{out: os.Stdout, home: home}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	r.ok("swampcy %s", revision())
	r.desktop(ctx, *output, *seat)
	r.accessibility(ctx)
	r.programs(exec.LookPath)
	r.viewer()
	if r.failed > 0 {
		fmt.Fprintf(r.out, "\n%d of these must be put right before swampcy works.\n", r.failed)
		return 1
	}
	return 0
}

func (r *report) desktop(ctx context.Context, output, seat string) {
	live := &desktop.Live{Getenv: os.Getenv, Seat: seat, Output: output}
	sess, err := live.Session()
	if err != nil {
		r.fail("session: %v", err)
		return
	}
	v, err := (&desktop.Sway{Socket: sess.SwaySock}).Version()
	if err != nil {
		r.fail("sway: %v", err)
		return
	}
	r.ok("sway %s", v)

	if out, err := live.Screen(); err != nil {
		r.fail("output: %v", err)
	} else {
		r.ok("output %s, %dx%d at scale %g", out.Name, out.Rect.Width, out.Rect.Height, max(out.Scale, 1))
		if _, err := exec.LookPath("grim"); err == nil { // programs says when it is not there
			start := time.Now()
			if _, _, err := live.Capture(ctx, &out.Rect, 1); err != nil {
				r.fail("screenshot: %v", err)
			} else {
				r.ok("screenshot taken in %d ms", time.Since(start).Milliseconds())
			}
		}
	}
	if seats, err := live.Seats(); err != nil {
		r.fail("seats: %v", err)
	} else {
		var names []string
		found := false
		for _, s := range seats {
			names = append(names, s.Name)
			found = found || s.Name == seat
		}
		if found {
			r.ok("seat %s (there are: %s)", seat, strings.Join(names, ", "))
		} else {
			r.fail("no seat named %q (there are: %s)", seat, strings.Join(names, ", "))
		}
	}

	globals, err := desktop.Globals(sess)
	if err != nil {
		r.fail("wayland: %v", err)
		return
	}
	for _, p := range protocols {
		switch v, there := globals[p.name]; {
		case !there:
			r.fail("%s: the compositor does not offer %s", p.use, p.name)
		case v < p.version:
			r.fail("%s: the compositor's %s is version %d, and %d is needed", p.use, p.name, v, p.version)
		default:
			r.ok("%s (%s)", p.use, p.name)
		}
	}
}

func (r *report) accessibility(ctx context.Context) {
	on, apps, err := (&desktop.A11y{BusAddress: sessionBus()}).Status(ctx)
	switch {
	case err != nil:
		r.warn("accessibility, for the widget tools: %v", err)
	case !on:
		r.warn("accessibility is off until a swampcy server starts; apps started before then have no tree")
	default:
		r.ok("accessibility is on, with %d apps on its bus", apps)
	}
}

func (r *report) programs(look func(string) (string, error)) {
	has := func(name string) bool { _, err := look(name); return err == nil }
	if has("grim") {
		r.ok("grim")
	} else {
		r.fail("grim is not installed: there are no screenshots without it")
	}
	switch {
	case has("img2webp"):
		r.ok("replays, with img2webp")
	case has("ffmpeg"):
		r.ok("replays, with ffmpeg")
	default:
		r.warn("neither img2webp nor ffmpeg is installed: replay cannot make clips")
	}
	if has("tesseract") {
		r.ok("find_text, with tesseract")
	} else {
		r.warn("tesseract is not installed: there is no find_text tool")
	}
}

// viewer checks what only `swampcy web` needs.
func (r *report) viewer() {
	works := 0
	for _, c := range []struct {
		name string
		open func(codec.Config) (codec.Encoder, error)
	}{{"AV1 (libaom)", codec.NewAV1}, {"H.264 (OpenH264)", codec.NewH264}} {
		if err := tryCodec(c.open); err != nil {
			r.warn("swampcy web: no %s: %v", c.name, err)
			continue
		}
		works++
		r.ok("swampcy web: %s encodes", c.name)
	}
	if works == 0 {
		r.warn("swampcy web needs one of those")
	}
	if _, err := web.TailnetIPv4(); err != nil {
		r.warn("swampcy web: %v", err)
	} else {
		r.ok("swampcy web: this machine is on a tailnet")
	}
}

// tryCodec encodes one small frame, which is also when an encoder checks that the
// library is laid out as it expects.
func tryCodec(open func(codec.Config) (codec.Encoder, error)) error {
	const w, h = 128, 128
	enc, err := open(codec.Config{Width: w, Height: h, FPS: 30, BitrateKbps: 1000, Threads: 1, H264Profile: "baseline"})
	if err != nil {
		return err
	}
	defer enc.Close()
	p, err := enc.Encode(codec.NewI420(w, h), true)
	if err == nil && len(p.Data) == 0 {
		err = errors.New("it encoded nothing")
	}
	return err
}
