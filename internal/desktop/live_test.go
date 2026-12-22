package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRealSway drives a sway of its own, headless and in a runtime directory of its
// own, through the tools: what the fakes cannot say is whether apps get the input.
func TestRealSway(t *testing.T) {
	for _, p := range []string{"sway", "grim", "foot"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skipf("%s is not installed", p)
		}
	}
	dir, err := os.MkdirTemp("", "swampcy") // short: a socket's path has at most 107 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	conf := filepath.Join(dir, "sway.conf")
	if err := os.WriteFile(conf, []byte("output HEADLESS-1 mode 1280x800 position 0 0 scale 1\nxwayland disable\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sway := exec.Command("sway", "--config", conf)
	sway.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "XDG_RUNTIME_DIR=" + dir,
		"WLR_BACKENDS=headless", "WLR_RENDERER=pixman", "WLR_LIBINPUT_NO_DEVICES=1"}
	var out strings.Builder
	sway.Stdout, sway.Stderr = &out, &out
	if err := sway.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // it takes its apps with it
		_ = sway.Process.Kill()
		_ = sway.Wait()
		if t.Failed() {
			t.Logf("sway said:\n%s", out.String())
		}
	})

	live := &Live{Getenv: func(k string) string { return map[string]string{"XDG_RUNTIME_DIR": dir}[k] }, TypeDelay: 2 * time.Millisecond, Seat: "seat0"}
	until := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: not within 10 s", what)
			}
		}
	}
	until("sway", func() bool { _, err := live.Screen(); return err == nil })
	d := &Desktop{Sway: live, Screen: live, Pointer: live, Keyboard: live, Launch: live.Launch, MaxEdge: 1280,
		Exited: live.Exited, Settle: live.Settle, LockInput: live.LockInput, PointerAt: live.PointerAt, SetPointerAt: live.SetPointerAt,
		Paused: live.Paused, ClipboardText: live.ClipboardText, SetClipboardText: live.SetClipboardText}
	cs := connect(t, d)
	do := func(tool string, args map[string]any) string {
		t.Helper()
		res := call(t, cs, tool, args)
		if res.IsError {
			t.Fatalf("%s: %s", tool, textOf(res))
		}
		return textOf(res)
	}

	if got := do("launch", map[string]any{"command": "foot --config=/dev/null sh", "wait_ms": 10000}); !strings.Contains(got, "app=foot") {
		t.Fatalf("launch: %s", got)
	}
	do("click", map[string]any{"x": 640, "y": 400})
	typed := filepath.Join(dir, "typed")
	do("type", map[string]any{"text": "printf %s 'Grüße, {World}' > " + typed + "\n"})
	until("what was typed", func() bool { b, _ := os.ReadFile(typed); return string(b) == "Grüße, {World}" })

	do("clipboard_set", map[string]any{"text": "from the clipboard"})
	if got := do("clipboard_get", nil); got != "from the clipboard" {
		t.Errorf("clipboard_get = %q", got)
	}
	pasted := filepath.Join(dir, "pasted")
	do("type", map[string]any{"text": "printf %s '"})
	do("key", map[string]any{"keys": "ctrl+shift+v"})
	do("type", map[string]any{"text": "' > " + pasted + "\n"})
	until("what was pasted", func() bool { b, _ := os.ReadFile(pasted); return string(b) == "from the clipboard" })

	if got := do("screenshot", nil); !strings.Contains(got, "Screen 1280x800") {
		t.Errorf("screenshot: %s", got)
	}

	if err := live.SetPaused(true); err != nil {
		t.Fatal(err)
	}
	if res := call(t, cs, "key", map[string]any{"keys": "Return"}); !res.IsError {
		t.Error("a key was pressed while paused")
	}
	if err := live.SetPaused(false); err != nil {
		t.Fatal(err)
	}
	do("type", map[string]any{"text": "exit\n"})
	until("foot's window to go", func() bool { tree, err := live.Tree(); return err == nil && len(tree.Windows()) == 0 })
}
