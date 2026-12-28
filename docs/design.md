# Design

Why swampcy is built the way it is. [spec.md](spec.md) says how the MCP server behaves and
[web.md](web.md) how `swampcy web` does; this file says why, what else was tried, and where
the design has known limits.

## Contents

- [What it is for](#what-it-is-for)
- [Headless sway, on Wayland](#headless-sway-on-wayland)
- [Attaching to a session it does not own](#attaching-to-a-session-it-does-not-own)
- [Its own virtual pointer and keyboard](#its-own-virtual-pointer-and-keyboard)
- [Typing on its own keyboard](#typing-on-its-own-keyboard)
- [A named seat and a named output](#a-named-seat-and-a-named-output)
- [Coordinates and screenshots](#coordinates-and-screenshots)
- [Accessibility through AT-SPI](#accessibility-through-at-spi)
- [Reading the screen's text](#reading-the-screens-text)
- [Saying which window is meant](#saying-which-window-is-meant)
- [Acting as a person](#acting-as-a-person)
- [Fewer round trips](#fewer-round-trips)
- [Dependencies](#dependencies)
- [Two desktops on two seats](#two-desktops-on-two-seats)
- [The web viewer](#the-web-viewer)
- [Opening apps on your desktop](#opening-apps-on-your-desktop)
- [Zoom](#zoom)
- [Single-seat apps through seat0](#single-seat-apps-through-seat0)
- [The clipboard, both ways](#the-clipboard-both-ways)
- [Files to and from the desktop](#files-to-and-from-the-desktop)
- [Replays](#replays)
- [Signing a browser in](#signing-a-browser-in)
- [Known limits](#known-limits)

## What it is for

A coding agent on a Linux machine, reached over SSH, should be able to open a GUI app, look
at it, and click and type in it. When swampcy was started, in October 2026, nothing did that
well:

- **Claude Code's own computer use was macOS only.** Its docs said computer use in the CLI
  was not available on Linux or Windows. The API's computer-use tool works on any OS, but it
  is a tool for an agent loop of your own, billed to an API key, not to a subscription a CLI
  agent runs on.
- **An MCP server's images reach the model.** Claude Code shows the model an image a tool
  returns, scaled to at most 2000 pixels a side. A third-party MCP server is therefore a
  complete route.
- **The mature third-party servers were X11.** The best drove an `Xvnc` display. On Wayland,
  a server that starts an isolated KWin session found that KWin's virtual backend never
  answers a screenshot request without a GPU, and there was no way to watch such a session
  live. The GNOME servers need a logged-in Shell. Nothing maintained drove a headless
  wlroots compositor.

So swampcy is an MCP server over stdio, started by the agent, that drives a headless sway
nobody sits at.

## Headless sway, on Wayland

A headless sway needs no GPU and no monitor. With `WLR_BACKENDS=headless` and
`WLR_RENDERER=pixman` it renders in software. wlroots gives a client everything swampcy
needs as protocols: screencopy for screenshots (through grim, or swampcy's own client), a
virtual pointer, and a virtual keyboard. AT-SPI, the accessibility bus, does not depend on
the compositor at all. Every piece is an ordinary distribution package.

Alternatives considered:

- **X11 (Xvnc or Xvfb) with an existing server.** Mature, but X11. Any X client can read
  every other client's input and windows, and the GUI stack is moving to Wayland; Chrome,
  GTK 4 and Qt all run natively there.
- **KWin's virtual session.** Would not take a screenshot without a GPU.
- **A GNOME Shell session.** Needs a logged-in user session and a heavier stack.

sway is the only compositor swampcy supports. Its IPC (`swaymsg`, the tree, `get_seats`),
its per-seat configuration and its headless outputs are all used directly.

## Attaching to a session it does not own

swampcy does not start sway. A separate user unit runs it (see
[`examples/swampcy-sway.service`](../examples/swampcy-sway.service)), and each MCP server
finds it from `SWAYSOCK` and `WAYLAND_DISPLAY`, or from the sockets in `XDG_RUNTIME_DIR`. It
refuses to guess between two sessions. It looks again whenever the session it knew stops
answering, so sway may start after swampcy or restart under it.

The reasons:

- Each agent session starts its own swampcy, and several may run at once. They share one
  desktop rather than each owning one.
- Apps outlive an agent session. A window opened by one session is still there for the next.
- A new swampcy binary takes effect at the next agent session without restarting the
  desktop. Restarting sway closes every app on it.

## Its own virtual pointer and keyboard

A headless sway has no input devices. Its seat offers apps neither a pointer nor a keyboard,
and nothing sent to it reaches them; sway's own `seat cursor` commands included, which is how
this was found. swampcy therefore holds a Wayland connection of its own for as long as the
session lives, with a virtual pointer (`zwlr_virtual_pointer_v1`) and a virtual keyboard
(`zwp_virtual_keyboard_v1`) on the seat.

It speaks the Wayland wire protocol with the Go standard library: a few requests, and file
descriptors passed both ways (keymaps out, clipboard pipes in). No libwayland, no cgo.

Holding the keyboard for the session's life matters for more than typing. sway sends apps
the active keyboard's keymap, only a keyboard that sends something becomes active, and a
seat whose last active keyboard has gone leaves apps with modifiers and no keymap. Chrome
crashes on that. So swampcy makes its keyboard active as soon as its keymap is set, and
presses a lone modifier before it launches an app.

Every click, drag and scroll arrives at its point from the pixel beside it. A window that
opens under a pointer that has not moved is never told the pointer is there, and moving to
where the pointer already is sends nothing. Native Wayland apps take the press anyway; an
XWayland app ignores the first one, so an agent's first click on a new dialog was lost.

## Typing on its own keyboard

swampcy first typed through wtype, which loads a keymap holding whatever characters it is
given. That had two costs:

- wtype's keyboard is created and destroyed on every run, leaving the seat with no active
  keyboard after each one; Chrome then crashed when it took focus.
- wtype binds a seat the way any client does, with no option to choose one. With two seats,
  two people (or a person and an agent) typing at once went into the same window,
  interleaved.

So swampcy types on its own keyboard. A character on the US keymap is typed as that key,
with Shift when it needs it. Anything else (accented letters, CJK, emoji, symbols) is typed
by giving the keyboard, for the moment, a keymap that holds exactly the characters needed,
then the US keymap back with the held modifiers restored. This is what wtype does, on a keyboard that never goes away. Keysym names are
limited to letters, digits and underscores before they are written into a keymap.

Which keys the characters go on matters. They were put on xkb's keycodes from 9 up, as wtype
does, and the first of those is Escape's. An app is told the key as well as the character, and
Chrome goes by the key for some: `é` typed alone was taken for Escape and lost, `日本語`
arrived as `本語`, and a text with 60 different characters pressed F1 to F10. So characters go
only on keys that type one on a US keyboard, 48 to a keymap, and a longer alphabet takes more
swaps.

The cost: a keymap swap reaches every app on the seat. GTK and Chrome take it; an app that
rebuilds expensive state on every keymap could notice.

## A named seat and a named output

Running two desktops ([below](#two-desktops-on-two-seats)) showed that a client that binds
"the" seat or "the" output binds an arbitrary one. sway announces one `wl_seat` per seat,
and swampcy had kept the last one announced; the web viewer's capture likewise bound the last
`wl_output`. Screenshots, being of the whole layout, came back at half size with every
coordinate moved.

So:

- The pointer and keyboard join the seat `-seat` names (default `seat0`). swampcy binds every
  `wl_seat` to learn its name.
- The MCP server sees and points at one output, `-output`, by default the one at the
  layout's top left. Not the first sway lists: sway lists `HEADLESS-2` before `HEADLESS-1`.
- The virtual pointer is created on that output, so its motion covers that output alone.
  An agent's pointer cannot leave its screen; it moves windows with `move_window`, a sway
  command, not by dragging.

## Coordinates and screenshots

Every coordinate an agent sends or reads is a pixel of swampcy's screenshot, and swampcy
converts to sway's layout itself. The agent never has to reason about scale. Screenshots are
scaled down so the long edge is at most `-max-edge` (default 1568), never up.

The example config fixes the agents' output at 1280×800, scale 1, so screenshots are sent
at the screen's own size and nothing is rescaled. A screenshot that size costs about 1,330
image tokens. `zoom` captures a region at full resolution for small text, without changing
any other tool's coordinates.

## Accessibility through AT-SPI

Pixels are a fallback. Most toolkits (GTK, Qt, Firefox, LibreOffice, Chromium and Electron
when asked) describe their widgets on AT-SPI, and acting on a widget by reference is more
reliable than clicking where it was drawn.

The difficulty is position. Wayland tells no client where its window is, so AT-SPI's screen
coordinates are meaningless. swampcy takes an element's extents in window coordinates and
adds the window's client-area origin from sway's tree. It matches an AT-SPI application to a
sway window by the D-Bus connection's process id, then by title.

Three corrections follow from what toolkits actually do:

- **Chrome on Wayland draws a shadow around its window, even when tiled.** Its frame is its
  whole surface, about 10 pixels larger on every side than the window sway places, and its
  elements count from that surface. When a frame is larger than the client area by a small
  margin, swampcy takes half the difference off each element.
- **GTK 4 reports widget bounds approximately.** It sums each widget's offset from its parent
  and gets some wrong: a few pixels to 12 pixels off in places. `click_element` therefore
  performs the widget's action rather than clicking its bounds. Only a click aimed from the
  outline (`pointer`) is affected.
- **A GTK button acts on a click 250 ms after it is asked to.** Its activation shows the
  button pressed for `ACTIVATE_TIMEOUT` (250 ms), emits `clicked` only then, and ignores
  another activation in the meantime. `click_element` used to return at once, so an agent
  pressing the same button twice in quick succession (calculator's "0" in "800", say) lost
  the second press, whether the calls were parallel or one after the other: three presses
  100 ms apart gave one digit. A screenshot taken straight after a click showed it not done
  yet. After a click action in a GTK app, `click_element` now waits 300 ms before returning,
  holding the input lock so the next action waits too. Other toolkits' actions are not
  delayed.

Chrome shows AT-SPI only its frame unless started with `--force-renderer-accessibility`, so
`launch` adds that flag to Chrome and Chromium. Three more things about Chrome's tree, found
by reading it rather than assuming:

- **Its actions have names only through `GetName`.** `GetActions` returns them empty, so the
  outline once ended every line in `actions: ,` and `click_element` fell back to the pointer.
- **A scrolled page's wrappers are "not showing".** The outermost section keeps the box it
  had at the top of the page, so skipping what is not showing skipped the whole page once it
  had been scrolled. Inside a web document swampcy looks into such containers.
- **Its bubbles are siblings of the window's frame**, not children and not windows in sway's
  tree, with positions counted from the main window's surface. They are outlined first.

With the repeats and the per-element noise left out, a Wikipedia article's visible outline
went from about 9,600 tokens to about 3,800. `launch` also sets
`QT_LINUX_ACCESSIBILITY_ALWAYS_ON=1` and `ACCESSIBILITY_ENABLED=1`, and swampcy turns
`org.a11y.Status.IsEnabled` on at start. Apps started another way may have no tree.

Every D-Bus call has a timeout, so a hung app cannot hang a tool.

A click by the pointer goes to whatever is drawn at the point, and the example config shows one
window at a time, the rest as tabs behind it. An element of a window behind has bounds like any
other, so clicking there once pressed something in the app in front, and `set_text` as a person
typed over it. The element's window is now brought forward first, and a click that would still
land in another window is refused.

## Reading the screen's text

Some apps put nothing on the accessibility bus: terminals, games, canvases, remote desktops. An
agent then has only the picture, and models place small text less well than they read it.
`find_text` runs tesseract on a capture and answers with where the words are.

tesseract is a program swampcy runs when it is there, as it runs grim, not a library it needs.
It is made for scanned pages, so it gets the screen at 2.5 times the size, and is told to look
for text anywhere rather than for a page's columns. In a try on a terminal at the default font
size, a whole 1280×800 screen took 0.6 s and part of one 0.1 s, and one capital at the left
edge was missed. So a search that finds nothing says that letters may have been misread, and
how many words were.

## Saying which window is meant

A click goes to whatever is at the point, and keys to whatever has focus, when they arrive. A
dialog can open between the screenshot and the click, and another agent on the same screen can
take the focus between two calls. Mostly that is a wasted step. Where it is not (`ctrl+w`,
Return in a chat), `expect_window` names the window the agent means. The check is made under the
input lock, after the pointer has arrived and just before the press, so another swampcy cannot
come between. An app that opens a window of its own in the last few milliseconds still can.

## Acting as a person

swampcy's ordinary input is what a program makes: the pointer is at one pixel and then at
another with nothing between, a button goes down and up 40 ms apart at the exact centre of a
widget, eighty characters arrive in a fifth of a second with no key held, and `click_element`
presses a button without the pointer going near it. Two things want better. Some sites watch
how they are used and refuse a visitor whose input no hand could make; Amazon is one. And a
UI under test is only half tested by input users never send: hover states, handlers on
motion, a search box that looks things up on each key.

So the same tools can act as a hand would, switched on site by site. `Human`
in `human.go` plans, and plans only: a pointer path is a list of points and waits, typing a
list of keys with a pause before each and a hold. The tools and the virtual keyboard carry
plans out. That keeps the planning testable with a seed and no clock.

- **The pointer's path** is a cubic Bézier bowed to one side by a few percent of its length,
  travelled on a minimum-jerk profile (slow, fast, slow) whose peak comes a third of the
  way through its time, give or take, with tremor added as noise that drifts and dies away at both ends. It takes
  `309 + 112·log2(distance/width + 1)` ms, Fitts's law, spread log-normally by a quarter. Points go out about every 8 ms, a 125 Hz mouse, each
  timed from when the last was due and not from when it was sent: sleeping the full gap
  after each send let the cost of sending add up, and Chrome saw a 111 Hz mouse.
- **Missing.** On a path of 40 pixels or more, in a fifth to a half of them by length, the
  first movement ends a few percent past the target, or sometimes short of it, and a second
  small one corrects. This is how aimed movements go: a fast one by eye, then corrections.
  The second begins when the first is 70 to 95% through and the two are added, so the
  pointer slows and turns without stopping in between.
- **Tuned against recordings.** The times and the place of the peak are fitted to the 2,350
  mouse movements of 100 pixels and more that the `cursory` library publishes, giving
  `Path` the same ends and a 40 pixel target (the recordings do not say how wide theirs
  were). Medians, with the middle 80%: time 712 ms (491 to 1096) in the recordings and 724
  (506 to 1053) here; peak speed 29% of the way through (12 to 49) and 30% (13 to 49). Only
  those statistics are used: replayed recordings can be matched to their public source.
  Still apart: people's paths are less straight (distance over length 0.93, 0.68 to 0.99;
  here 0.99, 0.88 to 1.00) and their peaks sharper (5.2 times the mean speed; here 2.9).
- **Where a click lands** is within two pixels of where it was asked for, since the agent may
  be aiming at something small. On a widget whose bounds are known it is anywhere about the
  middle.
- **Typing** draws each key's hold and the gap before it from log-normal distributions, with
  longer gaps after a space, after punctuation, and before a key that needs Shift or a
  reach. About three letters in a hundred are slips: the key beside the right one, or two
  letters swapped, noticed at once or a letter or two later, backspaced and typed again.
- **One person.** Each server draws a pace, 0.88 to 1.18, that scales all its times.

A slip presses a key the agent did not ask for. In a text field that is harmless, since
BackSpace takes it away. Where each key is a command it is not, so slips are only ever
letters, never come before a newline or tab is undone, and `typos: false` turns them off.
A field that completes what is typed as it is typed (a browser's address bar) is another
place for `typos: false`: BackSpace there may take away the completion and leave the slip.

A pointer can only click what is on the screen, where an action over the accessibility bus
reaches a widget anywhere. So as a person `click_element`, `set_text` and `set_value` first
scroll a widget that is out of view into it, with the wheel, and fail when that does not
work, not click whatever is at the screen's edge. And `set_text` types, so a line break in
its text would be Return and send the form: it refuses one and names the clipboard.

Acting as a person, one action can take the input lock for half a minute, so servers
waiting on it wait up to two minutes, not ten seconds, before going ahead without.

The pointer's place has to be known for a path to start from it, and sway does not say where
a seat's pointer is. Each server remembers where it put it and writes that to a file in the
runtime directory, beside the input lock, so a new server (one for each agent session)
carries on from where the last one stopped, not with a jump across the screen.

**The tools that asked the app** do it by hand instead. A page's script gets real, trusted
events from an AT-SPI action, so it is not the events that tell but what is missing around
them. Measured in Chrome: `click_element`'s action is a press, release and click in the same
millisecond at the widget's exact centre with no motion before it; `set_text` fills a field
with no key or `input` event at all; `set_value` moves a slider with no pointer or key; and
`scroll_to` moves the page two thousand pixels in one `scroll` event with no wheel. As a
person, the first two use the pointer and keyboard, `scroll_to` turns the wheel a few clicks
at a time until the element is in the middle of its window, sizing each turn by how far the
last one moved it, and `set_value` clicks the slider's track where the value lies and
finishes with arrow keys. Each falls back to asking the app only when the hand does not get
there (an element in a scrolling area the pointer is not over, a spin button hundreds of
steps away), and says so in its result, so the agent knows that one was not a person's.

Chrome has a quirk the slider needs: a click on a focused slider's track changes its value
but tells the accessibility bus nothing until a key is pressed. So when a click seems to
have done nothing, `set_value` presses one arrow key, away from the nearer end of the range,
and reads again before deciding what is left to do.

**One switch per site.** Which sites need a hand is something an agent finds out by being
refused, and should not have to find out twice. So the switch is kept by site in a file the
agent reads and writes through two tools, `site_settings` and `set_site_settings`, and every
later session, of any agent, acts on it. It is deliberately one boolean a site. The pieces
are only convincing together (a hand's pointer path followed by text that appears with no
keys is worse than neither), so there is nothing to tune apart, and an agent cannot leave a
site half-configured. `-as-human` is what holds where no setting does, and `as_human` on a
call is over both, for the one step that must be exact.

swampcy knows which site a window shows by asking the browser: the web document in a
window's accessibility tree carries its address (Chrome calls the attribute `URI`, Firefox
`DocURL`). Finding it walks the browser's toolbar, so it is remembered for five seconds
while the window's title stays, and not looked for at all while no site has a setting. A
window that is no browser has no site, and gets the setting for every site, `*`.

**What a page can still tell.** It changes input only, and not all of that. A review of the
code as a writer of bot detection would read it left these, the first the largest:

- *The machine.* The example session renders with pixman, so WebGL reports a software
  renderer or is missing; the screen is exactly 1280x800 with a window that fills it; it is
  Linux on a VM. No input changes that, nor the account, the address, or how many pages a
  minute are asked for. `navigator.webdriver` is false, since Chrome is started with no
  automation flag.
- *The pointer has no idle life.* It moves only on the way to an action, stops dead, and acts
  50 to 350 ms later. It never drifts while a page is read, never moves during a button's
  hold or between wheel turns, and never wanders off without clicking.
- *Timings are independent draws.* Key holds and gaps have a person's spread and overlap
  now and then, but no structure: no fast digraphs, no difference between hands, no rhythm
  across a word. Slips are always caught within two letters and always fixed.
- *Clicks are near the middle* of what the agent aimed at, since the agent aims at middles,
  with no lean towards the side the pointer came from.
- *Characters off the US keymap* come from a key no US keyboard has (`IntlBackslash`), or for
  accented letters from the plain letter's key with no dead key before it.
- *The falls back.* `scroll_to` and `set_value` ask the app when the hand fails, and say so.
  `key` with `hold_ms`, and a named `action` on `click_element`, are as they were. `launch`
  taps Shift once at whatever has focus, as a person would not.
- *One jump* when the pointer's place is not known (see [Known limits](#known-limits)).

The cost is time: a click takes about a second and typing about five characters a second.
An agent should paste long text, as a person would.

## Fewer round trips

Each tool call is a turn of the model, and that turn, not the tool, is where an agent's time
goes. The first tools made every step two turns (act, then `screenshot`), and a screenshot
taken straight after an action often showed the screen before it had answered. Three things
cut that, measured on a scripted task (open Chrome, go to a page, see it): six calls ending
on a screenshot of the still-blank page became three ending on the page.

- **`screenshot: true` on the action.** The picture comes back with the result, taken once
  the screen has stopped changing. Screencopy's `copy_with_damage` already tells swampcy when
  something is drawn, so "settled" is 200 ms without damage, not a guessed sleep. It is asked
  for, not the default: most steps need no look, and an image is some 1,300 tokens.
- **`batch`.** Steps that need no look in between (focus a field, type, press Return) go in
  one call, under one hold of the input lock.
- **`wait_for`.** A page load or a dialog is waited for by name, in the server, instead of
  by screenshots in a loop.

The input lock is a `flock` shared by every swampcy on the seat. Without it two agents
typing at once produced `babababa…`; with it, one's text and then the other's. It does not
give each agent a screen or a focus of its own: they still share both.

## Dependencies

swampcy is Go, built with `CGO_ENABLED=0`. A dependency is added when the standard library
cannot do the job safely:

- `github.com/godbus/dbus/v5`, because AT-SPI is D-Bus and the standard library has no D-Bus
  client.
- `github.com/modelcontextprotocol/go-sdk`, chosen over a JSON-RPC loop on the standard
  library, which could have done the job. The SDK keeps up with the protocol's versions and
  infers and checks the tools' input schemas.
- `github.com/google/jsonschema-go`, which the SDK already brings: `batch` checks each
  step's arguments against the same schema the SDK checks a direct call against.
- `github.com/pion/webrtc/v4` and `github.com/pion/interceptor`, for `swampcy web`: the
  standard library has no ICE, DTLS, SRTP, SCTP, RTP packetisation or congestion control.
- `github.com/ebitengine/purego`, to call libaom and OpenH264 at run time without cgo.

The Wayland client needs nothing beyond the standard library.

## Two desktops on two seats

Watching the agents' screen is not the same as using the machine. A tap from a phone moved
the agents' focus, and the screen was the agents' size whatever device looked at it. So
there are two desktops, chosen when connecting:

- **The agents'**, `HEADLESS-1`: fixed at 1280×800, the size screenshots are sent at. You
  watch it, or help directly.
- **Yours** (the owner's, in the flags and the config), `HEADLESS-2`, to its right:
  `swampcy web` sizes it to each viewer that asks for it.

They share apps as windows, not processes. A Chrome window on your desktop is the same
Chrome, with the same profile, as the agents'. Windows move between the desktops with a
button in the page, and with the `move_window` tool for agents.

Two shapes were tried:

- **A second sway session** isolates completely, but a window cannot move between
  compositors, and Chrome cannot open one profile twice.
- **One sway with two outputs and two seats** keeps windows movable. It needed the named
  seat and output and swampcy's own keyboard, above. With those, two seats typing at once
  into two windows of one GNOME Text Editor process did not cross: ASCII, accented letters,
  CJK, emoji and symbols, with one side's shortcuts interleaved with the other's keymap swaps.

The second was chosen. What it taught:

- `seat0` is the agents'. Every MCP server joins it by default, and **sway's commands act on
  seat0 even while the other seat is in use.** The second seat, `owner`, is yours:
  `swampcy web -seat owner` puts every viewer's input there, on either desktop.
- **Seats are declared in sway's config, never at run time.** Declaring one in a running
  sway took the devices off the existing seats.
- **New windows open where seat0's focus is.** The config focuses the agents' output at
  start, and `launch` moves a window that opened elsewhere to the agent's output.
- **A window moved between outputs can take seat0's focus with it.** If seat0's focus
  followed a window to your desktop, an agent's next keys would land in your app. So a move
  away from the agents keeps their focus on their desktop: on the window they had focused
  when there is another one there, and otherwise on their output (`focus output`). This holds
  for the page's moves and for `move_window`.

Without the second output or seat, `swampcy web` still works: it offers only the agents'
desktop, and shares the first seat.

## The web viewer

`swampcy web` is a subcommand, not a second binary: a long-running server beside the MCP
servers agents start. It shows either desktop in a browser, a phone's included, and sends
taps, clicks and keys back.

### WebRTC rather than VNC

The first viewer was wayvnc on loopback, reached through an SSH tunnel. That works from a
laptop and not from a phone, and wayvnc's per-client seats (`-t`) leak one seat per
connection, with a client's devices left on its seat after it leaves. The goal was the
desktop on a phone, as responsive as possible, with effort to build not counted as a cost.

The picture is a WebRTC video track; input comes back on a WebRTC data channel. Media and
data go over UDP straight to the machine, port 7683 by default, with host candidates only:
no STUN, no TURN, ICE-lite. Only a browser that completed the authenticated signalling can
finish the DTLS handshake, because the fingerprints travel over that signalling WebSocket.
The budget is about 15–20 ms to capture, encode and decode, on top of the network's round
trip.

wayvnc is not in the example config. A VNC server on loopback still works if you want one.

### AV1 and H.264, loaded through purego

A scripted 22-second desktop workload (typing, scrolling syntax-coloured code, page jumps,
clicking a calculator, dragging a window) was encoded at 1280×800 on an 8-vCPU VM with no
GPU, only on the frames sway reported as changed:

| Encoder | kbit/s | PSNR | Largest packet | CPU per frame, one thread | Latency, four threads |
|---|---|---|---|---|---|
| libaom AV1, real-time, speed 10, screen tools, constant quality | 320 | 52.4 dB | 58 KB | 6.0 ms | 4.4 ms |
| libvpx VP9, real-time, screen tuning | 891 | 42.9 dB | 94 KB | 5.2 ms | 2.5 ms |
| OpenH264, screen-content mode | 586 | 43.1 dB | 53 KB | 5.3 ms | |
| OpenH264, camera mode, CABAC | 1043 | 41.0 dB | 63 KB | 2.1 ms | |
| x264 veryfast, zerolatency | 660 | 36.5 dB | 59 KB | 4.6 ms | |
| SVT-AV1 preset 12, screen content | 755 | 43.6 dB | 189 KB | 4.1 ms | |

AV1's screen-content tools (palette mode, intra block copy) give near-lossless text at a
third of H.264's bits. Safari decodes AV1 over WebRTC only on devices with a hardware
decoder (iPhone 15 Pro and later, M3 Macs and later); Apple has no software AV1 decoder. So:

- **AV1 from libaom** when the browser offers it: real-time mode, speed 10, screen-content
  tools, constant quality 24 under a bitrate cap that follows the network (transport-wide
  congestion control and Google's estimator).
- **H.264 from OpenH264** otherwise, in screen-content mode, High profile when the browser
  accepts it. x264 came last of the H.264 encoders on this content.

Both libraries are loaded at run time through purego, so the build stays `CGO_ENABLED=0` and
cross-compiles. The price is calling C structs through offsets. `go generate ./internal/codec`
writes them: `internal/codec/gen` downloads the headers of each library release it lists and
asks a C compiler, and stops if a number differs between releases. The result is committed, so
only whoever runs it needs a compiler. To support a new release, add it to `gen/libs.go`. Each encoder
reads the library's defaults back at the offsets it uses before encoding, and refuses to
encode when they do not match; a library update that changes a layout fails loudly rather
than encoding garbage. Check the log after upgrading libaom or OpenH264.

Without a GPU, encoding is in software: about 36% of one core while the screen changes
continuously at 60 fps. A GPU or VA-API device would make hardware encoding the better
choice; swampcy does not use one.

### Encoding only what changed

screencopy's `copy_with_damage` holds each copy until sway has something new and says which
rectangles changed. Only those are converted to the encoder's colour format. A keyframe is
sent when the viewer reports loss or asks, and at a session's start, never on a schedule. An
idle desktop costs no CPU and no bytes.

### Who gets in

`swampcy web` listens on loopback only and refuses to start otherwise. It is meant to sit
behind `tailscale serve`, which terminates TLS, removes any `Tailscale-User-Login` header the
client sent, and sets it from the WireGuard peer's identity. `swampcy web` lets in one login,
`-login`, exactly, and the signalling WebSocket one `Origin`, exactly. Every response carries
a Content-Security-Policy that allows only the page's own origin and no framing.

The WebRTC UDP port is not behind `tailscale serve`. It is bound to the machine's Tailscale
IPv4 address only, never to every address, and speaks only ICE and DTLS-SRTP for a session
the authenticated WebSocket set up.

This is simple, and it rests on an assumption; see [Known limits](#known-limits).

### One viewer at a time

A new viewer ends the old session, whose page is told so and stops reconnecting. One seat
for viewers' input means two viewers would fight over one pointer.

## Opening apps on your desktop

New windows open where seat0's focus is, on the agents' desktop. Without a launcher, the
only way to start something on your desktop was to ask an agent to `launch` it and move it,
or to open it on the agents' desktop and bring it across.

The page lists the apps installed, from the freedesktop desktop entries in
`$XDG_DATA_HOME/applications` and `$XDG_DATA_DIRS`. Games a launcher such as Steam installs
appear there by themselves. The rules:

- **The page names an entry, never a command.** The server starts an ID only if a fresh scan
  finds it, and only if it is plain characters ending in `.desktop`, since it goes into a
  sway command: `exec gtk-launch <id>`.
- **It runs through sway's `exec`**, so the app gets sway's environment, XWayland's
  `DISPLAY` included, for X11-only apps. (The MCP `launch` tool removes `DISPLAY` on
  purpose.) `gtk-launch` applies the entry's `Exec` quoting and field codes.
- **It follows the app's windows for three minutes.** The first app tried this way, Steam,
  opened an updater window, closed it, and started again with a new window, which a
  launcher watching only the first window missed. So every new window that looks like the
  app's (its `StartupWMClass`, or its desktop file ID, against the window's app ID or X11
  class, ignoring case) is moved to your desktop for three minutes. If none looks like it
  after 45 seconds, the first new window is taken.

The launcher can start any installed app, a terminal among them, so `swampcy web` can give
a shell as the user it runs as.

## Zoom

Your desktop is first sized to the page: its CSS size at its pixel ratio, capped at 2560×1600
pixels. At a phone's pixel ratio of 3 that is 390×844 points in portrait, too narrow for some
dialogs, and an X11 app cannot adapt; XWayland apps are also drawn at 1× and scaled up.

So the output's mode stays the viewer's device pixels and its sway scale is a zoom, from 1 to
that pixel ratio, by quarters. At the most, apps are the viewer's own size; lower, they have
more room in the same pixels. The page keeps the choice per device and applies it by
connecting again. What is gained in room is lost in size.

## Single-seat apps through seat0

With two seats, taps from the page often did nothing in Chrome. A Wayland trace showed why:
Chrome's Ozone/Wayland connection, which owns its windows, binds the first `wl_seat` the
compositor offers (sway's `seat0`) and ignores the rest. sway sends a seat's events only to a
client's pointer and keyboard for that seat, so input on the `owner` seat never reached any
Chrome window, on either desktop. GTK apps and foot get it. Chromium has never supported more
than one seat.

The agents' seat cannot simply become yours (that is why there are two), moving Chrome to the
second seat would take it from the agents, and XWayland also takes one seat. So
`swampcy web` borrows the first seat for such apps:

- It keeps a second virtual pointer and keyboard per output, on seat0. When the window under
  a press is one whose app ID or X11 class matches `-single-seat-apps` (Chrome, Chromium,
  Brave and Edge by default), the input goes through seat0; otherwise through yours. A
  release goes where its press went. Keys follow your last press.
- **seat0's focus is lent while you use such a window, and given back** after 1.5 s with no
  input and nothing held, to the window the agents had focused, or to their output. It is not
  given back if an agent has meanwhile moved seat0's focus.
- While focus is lent, a press on no window in the tree also goes through seat0, because
  Chrome's menus and lists are popups the tree does not show.

The cost is that while you use Chrome, and for 1.5 s after, an agent's `type` or `key` goes
into your Chrome window. The agents' window loses keyboard focus on each loan and return,
and Chrome may close an open menu when the loan ends. The two pointers share one cursor on
seat0; each moves to its own point before pressing, but hover effects follow whichever moved
last. `-single-seat-apps ""` turns all of this off.

Two smaller fixes came with it: a press waits 20 ms after its move (GTK 4 ignores a press
with no time before it), and the page counts a touch as a tap up to 16 CSS pixels of drift,
since a fingertip rolls further than 10 as it lifts.

## The clipboard, both ways

The page first pasted by typing the text on the virtual keyboard. Typing turns every newline
into an Enter press, so a chat app sent a multi-line paste as several messages, and long text
typed slowly. On a desktop browser ⌘V reached the remote as Super+V and pasted nothing.

A Wayland clipboard is a selection some client offers; an app that pastes gets a pipe to read
it from. wlroots' data-control protocol (`zwlr_data_control_manager_v1`) lets a client with no
window set a seat's selection. So a paste is its own message: `swampcy web` makes the text the
selection of the seat the shortcut goes through (below), and only
once the compositor has it presses Ctrl+V there. If the selection cannot be set nothing is
pressed, since Ctrl+V would paste whatever was there before. A selection lasts only as long
as the connection that set it, so the server holds one clipboard connection per seat for its
life.

On ⌘V the page lets the browser paste into a hidden textarea and reads the text there, so the
keyboard path never asks for clipboard permission. A paste button uses
`navigator.clipboard.readText()`, and the browser asks first.

**Copying out.** On ⌘C the server presses the app's copy shortcut, waits for the seat's next
selection and sends its text to the page. It waits for a new one, so a shortcut that copied
nothing never hands over old text as if it had. A browser lets a page write the clipboard only
while it handles a click or a key, so the page starts the write at once, with the text promised.
The copy button presses nothing: it sends what is on the desktop's clipboard already. An
agent's copy never reaches your device unless you press that button.

**Which keys.** In a terminal Ctrl+C interrupts, so ⌘C and ⌘V press Ctrl+Shift+C and V in the
terminals swampcy knows by app ID. Ctrl's own shortcuts are pressed as you pressed them, Shift
and all: vim keeps its Ctrl+V, and Ctrl+C still interrupts. What they copy comes to your device
too. Off a Mac, Ctrl+V pastes your device's clipboard.

**Which clipboard is newer.** After you copy on the desktop and stay on the page, a paste there
is of the desktop's own clipboard, so pictures and formatting survive. Once the page loses
focus you may have copied something elsewhere, which it cannot see, so the next paste is of your
device's. A copy off your device that has no text pastes the desktop's.

**Two seats, two clipboards.** Each seat has its own, and GTK (Firefox too) uses only the first
seat's, whichever seat the keys came from; sway then drops its copy, since seat0 never touched
the app. So the server sends clipboard shortcuts through seat0 to every app but terminals,
lending it seat0's focus as [for Chrome](#single-seat-apps-through-seat0). What you copy on
one seat is carried to the other: from seat0 at once, and to seat0 when you next use an app
there, so it does not take the agents' clipboard before it must. What the agents copy is not
carried, and your paste puts your own text back first. swampcy marks the selections it sets
with a MIME type of its own, to tell them from an app's.

Limits: text only between your device and the desktop. A paste is one data-channel message,
about 64 KB, refused rather than split; a copy is under 1 MB. Text you paste or copy
reaches seat0, the agents' seat, where an agent can read it. Do not paste a secret there and
leave an agent working on the desktop.

## Files to and from the desktop

Getting a photo from a phone into an upload form on the desktop, or a download back out, took a
second tool. The page now does both, for one directory.

One directory, not the file system: the page is for the owner, who could reach every file some
other way, but a browser left open should not be a file manager. Go's `os.Root` opens each file,
so neither a name nor a symbolic link leads out of it. Files are sent back only as attachments,
because an HTML file opened on the page's own origin could drive the desktop. An upload checks
`Origin` as the WebSocket does, or any site open in the owner's browser could put files on the
machine.

They go over HTTPS through `tailscale serve`, not the WebRTC data channel, whose messages are
small and share the way with input. The agents run as the same user, so they can read what is
sent and leave files to be fetched.

## Replays

When an agent does something on the screen, a person may want to see what happened, not only
read a sentence about it: a short animated clip under the agent's reply, say.

- **A frame after each acting tool, in memory.** After `click`, `click_element`, `key`,
  `type`, `scroll`, `drag`, `launch` and `set_text` succeed, swampcy captures its output at
  640 pixels wide about 300 ms later, without making the tool wait, into a ring of the last
  40 frames. When the ring has had nothing for a minute it also captures the screen before
  the action, so a clip opens on the scene. The ring belongs to one MCP session and is never
  written to disk by itself.
- **A `replay` tool writes a clip:** an animated WebP at 2 to 4 fps from the last 30 minutes'
  frames, through `img2webp` or ffmpeg, falling back to an ffmpeg GIF. Running those as
  programs, as grim is run, adds no Go dependency. It returns the path and empties the ring.
- **Clips stay on the machine, in one private directory**, by default
  `$XDG_STATE_HOME/swampcy/replays` (else `~/.local/state/swampcy/replays`). swampcy makes it
  0700 and writes each clip 0600 by renaming a temporary file into place. Clips expire after
  seven days, and swampcy deletes only files it named.
- **Nothing logs or sends a clip's contents.** The tool's description tells the agent never to
  send or upload one. Serving clips to a person is another program's job, and it should serve
  them only to that person, authenticated.

Screenshots go to the agent over stdio and are gone afterwards; a clip is a file that outlives
the tool call. If a browser on the screen is signed in to your accounts, a clip can show
them. Every agent on the machine can already see the screen, so a clip gives them nothing new;
the new exposure is a file that stays around. `-replay=false` turns all of it off.

## Signing a browser in

The apps on swampcy's screen run as the user swampcy runs as. A file chooser there can open
anything that user can, `~/.config` included. swampcy does not separate the driven apps from
the user's own credentials, and does not try to.

Whether to sign a browser on that screen in to your own accounts is your decision, and it
changes what an agent can do. The case for it: an agent with a signed-in browser can do on the
web what you could, which is much of what makes it useful. If you do it:

- **Sign in by hand, through `swampcy web`.** Type passwords and second factors yourself, so
  they never pass through an agent's transcript. Only the session cookies stay on the machine.
- **Any agent with swampcy can then act as you on those sites.** That is every agent session
  on the machine, several at once, each limited only by its permission prompts and its own
  judgment. Nothing in swampcy or the browser tells one agent's use from another's.
- **A web page can steer an agent with your accounts in the same window.** The screen is a
  way in for prompt injection: a page or document shown on it can carry instructions.
  swampcy has no screenshot classifier; do not assume one.
- **The cookies are readable by anything running as that user.** Copying the profile copies
  the sessions.
- **The record is the agents' transcripts, and the action log,** which says when a tool acted, in
  which app and on which site, but not what it did there. The sites' own account activity pages are the other side of it.
- **A sign-in on your desktop is the agents' too,** since it is the same browser and profile.
- **Undoing it is signing out**, or deleting the browser's profile. Restoring a VM snapshot
  does not undo sessions made after it.

The safe default is not to sign in to anything that matters. The case against is strongest
on a machine anyone else can reach.

## Pausing, and limits on sites

A person watching an agent go wrong could only watch, or take the keyboard and race it. A pause is
a file in the runtime directory, because the viewer and each agent's server are separate
processes with nothing else in common. It is checked before a tool starts and again at each
motion, press and stroke, since a drag or a paragraph typed as a person would goes on for a while.

Limits use the site swampcy already works out for acting as a person. They live in the same
file, but `set_site_settings` only carries them over: a limit the agent could lift is no limit.

## Known limits

- **A pause and the site limits are not a sandbox.** An agent with a shell runs as you and can
  remove the file or edit the settings. A page whose address the browser does not give the
  accessibility bus is not limited, and a page can change between the check and the click.

- **`swampcy web` trusts the `Tailscale-User-Login` header from anything that can reach its
  loopback port.** `tailscale serve` sets that header honestly, but any local process can
  connect to `127.0.0.1:7682` and send whatever header it likes. The design assumes a
  single-user machine, where every local process already runs as you. Do not run it on a
  machine shared with users you do not trust.
- **One login and one viewer.** It lets in exactly one Tailscale login, and a new viewer ends
  the old one.
- **The UDP port is outside `tailscale serve`**, on the machine's Tailscale IPv4 address. It
  speaks only ICE and DTLS-SRTP for a session the WebSocket set up, but it is a listener of
  its own.
- **Apps run as you.** No sandbox or separate user stands between the driven apps and your
  files and logins. See [Signing a browser in](#signing-a-browser-in).
- **No prompt-injection screening.** Anything shown on the screen can carry instructions.
- **Tool inputs may be logged by the MCP client.** swampcy logs no tool arguments, but a
  client that logs tool inputs will record the text of `type` and `set_text`, which may be
  typed into a signed-in browser.
- **Software encoding through generated C struct offsets.** A library update that moves a
  layout makes swampcy refuse to encode until they are generated again.
- **Keymap swaps reach every app on the seat** when typing characters off the US keymap.
- **Chrome turns a typed character beyond U+FFFF into another**: `type` of 😀 (U+1F600)
  leaves U+F600 in a Chrome field, as a person or not. Paste such text.
- **A window's site is what it showed up to five seconds ago** when its title has not
  changed since, so the first action after a move between two sites with the same title may
  go by the old site's setting. In an iframe from another site, the page's own site decides.
- **As a person, the pointer's place is only what swampcy servers did with it.** After a
  viewer on the same seat has moved the pointer, the next path starts from the old place, and
  the app sees one jump. Characters off the US keymap are typed with a keymap swap each.
- **A selection `clipboard_set` made is gone when that swampcy exits**, since a Wayland
  selection lives in the client that set it and the example session runs no clipboard manager.
- **A popup is outlined with every window of its app**, since AT-SPI does not say which one
  it belongs to; with two Chrome windows its bounds are right for only one.
- **`find_elements` with `all` reads the whole tree**: about 2.5 s for a long article.
- **An agent's pointer cannot leave its output.** It moves windows with `move_window`.
- **GTK 4's widget bounds are a few pixels off.** Prefer `click_element`'s actions.
- **A click action on a GTK app takes 300 ms**, waiting for GTK's button activation to finish.
- **A seat can be left with no active keyboard** when a swampcy process exits, and Chrome
  crashes the next time it takes focus, until some swampcy types or launches something.
  `launch` guards against it; an app focused another way may not.
- **Single-seat apps are matched by name.** An Electron app also binds only the first seat but
  is not matched by default; add it to `-single-seat-apps`. Whether XWayland passes a second
  seat's input through was not tested. While you use Chrome, an agent's keys go into it.
- **The launcher can move the wrong window.** A single-instance app may raise an existing
  window on the agents' desktop instead of opening one; another window of the same app opened
  in the three minutes after a launch is moved too.
- **`find_text` misreads some letters**, small ones most, and sees only what is on the screen.
- **`expect_window` does not know menus**: sway does not list them, so one is taken for the
  window under it.
- **The clipboard between your device and the desktop is text only**, a paste at most one
  data-channel message. ⌘C and ⌘V also press and release Super on the remote, because the page
  sends ⌘ before it knows what will follow.
- **Copy and Paste in a GTK app's menu do not work on the owner's seat**: only the shortcuts
  go through seat0. Adding the app to `-single-seat-apps` sends all its input there.
- **An agent that copies while you are using an app through seat0 is taken for you.**
- **Restarting sway closes every app on both desktops.**
- **sway only.** Another compositor would need its own seat, output and input handling.
