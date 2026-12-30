# swampcy, the MCP server

How `swampcy` behaves as an MCP server. The code is `main.go` and `internal/desktop/`.
`swampcy web` is specified in [web.md](web.md), and the reasons behind both are in
[design.md](design.md). The key words MUST, MUST NOT, SHOULD and MAY are used as in RFC 2119.

## Overview

`swampcy` is an MCP server spoken over stdio. An agent starts it; it finds a running sway
session and gives the agent tools to see that session's screen, move its pointer, type on its
keyboard, start apps on it, and read and operate the apps' widgets through AT-SPI. It holds
no session of its own and serves nothing on the network.

## Requirements

### The session

- swampcy MUST take the sway IPC socket from `SWAYSOCK` and the Wayland display from
  `WAYLAND_DISPLAY` when they are set.
- Otherwise it MUST look in `XDG_RUNTIME_DIR` (`/run/user/<uid>` when that is unset): for
  `sway-ipc.<uid>.*.sock` sockets that answer a version request, and for `wayland-*` sockets
  without a `.lock` suffix. When it finds more than one of either, it MUST fail with an error
  naming them, not choose one.
- It MUST start and serve its tools even when no session is found, and each tool MUST look
  for the session again when the one it knew stops answering. A tool called with no session
  MUST return a tool error saying how to start one.
- Programs swampcy runs for the session (grim, launched apps) MUST get swampcy's
  environment with `WAYLAND_DISPLAY`, `SWAYSOCK`, `XDG_RUNTIME_DIR` and
  `XDG_SESSION_TYPE=wayland` set to the session's, with `DISPLAY` removed, and with
  `DBUS_SESSION_BUS_ADDRESS` defaulted to `unix:path=$XDG_RUNTIME_DIR/bus`.

### Coordinates

- Every coordinate a tool takes or returns MUST be a pixel of swampcy's full-screen
  screenshot. swampcy MUST convert between those and sway's layout itself.
- The MCP server MUST see one output: the one `-output` names, or without it the one at the
  layout's top left (leftmost, then topmost; not the first sway lists). A name that is not an
  active output MUST be a tool error that lists the outputs there are.
- A screenshot MUST be that output, scaled down when its long edge exceeds `-max-edge`
  (default 1568) so that the long edge equals it, and never scaled up.
- A point outside the screenshot MUST be refused with a tool error, not clamped.

### Seeing

- `screenshot` MUST return the image as MCP image content, followed by text giving its size,
  the layout's size when it was scaled, and the focused window.
- Screenshots MUST be PNG, or JPEG with `-jpeg`.
- `zoom` MUST capture the given rectangle magnified three times over the screenshot, or to
  the output's own scale when that is finer, and less only to keep its long edge within
  `-max-edge`. It MUST say that other tools' coordinates are unchanged, and when the image
  holds more pixels than the output drew, that it is enlarged.
- `find_text` MUST be offered only when `tesseract` is on PATH at start. It MUST read a capture
  of the screen, or of the region given, enlarged 2.5 times (less to keep the long edge within
  4000), in the languages `-ocr-lang` names (default `eng`), and return each place the text is
  found, ignoring case and spacing, within one line, as the words there with their bounds and
  centre in screenshot pixels; without `text`, every line. Words tesseract is less than 30%
  sure of MUST be left out. The capture MUST reach tesseract through a pipe, not a file.
- A tool that acts (`click`, `move`, `drag`, `mouse_down`, `mouse_up`, `scroll`, `type`, `key`,
  `focus_window`, `close_window`, `launch`, `click_element`, `set_text`, `set_value`,
  `scroll_to`, `wait`, `wait_for`, `batch`) MUST accept `screenshot`. When it is true and the
  tool succeeded, the result MUST end with the screen as `screenshot` returns it, captured
  once nothing on the output has changed for 200 ms (as screencopy's damage reports it),
  starting 120 ms after the action, or after 2.5 s whatever it is doing; in the last case the
  result MUST say the screen was still changing. Without `screenshot` no image is returned.
- `windows` MUST list every window in sway's tree, tiled and floating, with its container id,
  title, app id (or X11 class), process id, bounds, workspace, and whether it is floating or
  focused. A window on another output than swampcy's MUST say which, and that it is not in
  screenshots and cannot be clicked.

### Acting

- Pointer, keyboard, focus, launch and element actions MUST be serialised: a tool that moves
  the pointer or presses keys MUST NOT interleave with another, even when the agent calls
  tools in parallel.
- The same tools MUST be serialised across every swampcy on the seat, by an exclusive `flock`
  on `$XDG_RUNTIME_DIR/swampcy/input-<seat>.lock` held for the action (for the whole of a
  `batch`). A lock not had within two minutes MUST be gone without, with a warning logged.
- `click` MUST move the pointer to the point and press and release the button `count` times
  (1 to 3); `button` is `left`, `right` or `middle`. `modifiers` (`ctrl`, `shift`, `alt`,
  `super`, joined with `+`) MUST be held on swampcy's keyboard from before the first press
  until after the last release, and released if a step fails. `scroll` takes them likewise.
- `click`, `drag`, `mouse_down`, `scroll`, `type` and `key` MUST take `expect_window`, a window
  id. With it, once the input lock is held and the pointer is there, and before anything is
  pressed or scrolled, the window that would get the input (the one drawn at the point, or for
  `type` and `key` the focused one) MUST be that one, or the tool MUST fail, naming the window
  that would have got it. A menu counts as the window drawn under it.
- `drag` MUST press at the start, pass through intermediate points to the end, and release,
  releasing the button if any step fails. With `via` it MUST pass through those points in
  order; with `hold_ms` (at most 5000) it MUST pause that long between pressing and moving.
- `mouse_down` MUST move to its point and press the button, leaving it held; `mouse_up` MUST
  release it, moving first when given a point.
- `key` with `repeat` (1 to 100) MUST press its keys that many times; with `hold_ms` (at most
  10000) it MUST hold the one combination given down that long, and MUST refuse more than one
  combination, or a key that is not on the US keymap.
- `clipboard_get` MUST return the text of the seat's selection, read through
  `zwlr_data_control_device_v1`, at most 20,000 characters; `clipboard_set` MUST make its text
  the selection, which lasts as long as that swampcy runs or until something replaces it.
- `wait` MUST wait `ms` (at most 30000). `wait_for` MUST look every 250 ms for a widget
  matching `name` and `role` as `find_elements` does, or with `title` for a window whose title
  or app contains it, until one is there (or with `gone`, until none is), and MUST return a
  tool error after `timeout_ms` (default 5000, at most 60000). With `gone`, a widget MUST NOT
  be taken to be gone when an app did not answer or its tree was too large to search whole, or
  when the window named has no accessibility tree; one whose window has closed is gone.
- `batch` MUST run its actions (1 to 25, any tool but `batch` and `replay`) in order, checking
  each one's arguments against that tool's schema, pausing 80 ms after one that acts, and
  MUST stop at the first that fails, returning what ran, the failure, and how many did not run.
- `close_window` MUST send the window sway's `kill`, wait up to 1.5 s for it to go, and say so
  when it is still there.
- `scroll` MUST move the pointer to the point and send `amount` (1 to 50) wheel clicks.
- swampcy MUST hold, for as long as the session answers, a Wayland connection with a virtual
  pointer (`zwlr_virtual_pointer_v1`) and a virtual keyboard (`zwp_virtual_keyboard_v1`,
  given a US keymap), creating them at start when a session is found and again when the
  connection dies. A headless sway has no input devices without them.
- They MUST join the seat `-seat` names (default `seat0`). sway announces one `wl_seat` per
  seat, so swampcy MUST bind each to learn its name and use the one named, and MUST fail
  naming the seats there are when none is. The pointer MUST be created on swampcy's output
  (`create_virtual_pointer_with_output`), so that its motion covers that output alone.
- The virtual keyboard MUST make itself the seat's active keyboard once its keymap is set, by
  sending a modifiers change (Shift held, then nothing) with no key: sway sends apps the
  active keyboard's keymap, only a keyboard that sends something becomes active, and apps
  that take focus on a seat with none get modifiers with no keymap (Chrome crashes on them).
- The pointer MUST be driven through the virtual pointer: absolute motion over its output,
  buttons as evdev codes, and wheel clicks as discrete axis events, each followed by a frame.
- `click` MUST pause about 20 ms after moving, hold each button about 40 ms, and leave about
  60 ms between repeated clicks: GTK 4 ignores a press and release with no time between them.
- `click`, `drag` and `scroll` MUST bring the pointer to their point from the pixel beside it
  on the same output, so the window there sees it move: a window that opens under a still
  pointer gets no motion, and an XWayland app then ignores the first press.
- `type` MUST type on swampcy's own virtual keyboard, so that the text lands on its seat. A
  character on the US keymap MUST be typed as that key, with Shift when it needs it, unless
  a modifier is held. Any other text MUST be typed by giving the keyboard a keymap that holds
  exactly the characters needed, with no
  modifiers set, and then the US keymap back with the modifiers held restored. That keymap MUST
  put characters only on keys that type one on a US keyboard and on evdev key 86, so at most
  48 to a keymap, and Return and Tab on their own keys: Chrome takes a character on Escape's
  key for Escape. Newline and
  carriage return MUST be typed as Return and tab as Tab; any other control character MUST be
  refused. `-type-delay` (default 2 ms) is the pause after each character.
- `key` MUST accept space-separated combinations of modifiers (`ctrl`, `shift`, `alt`,
  `super`, `altgr` and their aliases) and one key each, map common names (Enter, Esc,
  PageDown) to XKB keysyms, take any single character as the key that types it (`?`, `A`,
  `é`; with modifiers, a letter's case is ignored), pass unknown names through as keysyms, and
  refuse an unknown modifier. A key on the US keymap MUST be pressed with its modifier keys held around
  it. Any other keysym MUST be pressed on a keymap of its own with the modifiers sent as a
  mask, and the US keymap given back. A keysym name MUST be refused unless it is 1 to 64
  letters, digits and underscores, since it is written into a keymap.
- `focus_window` MUST refuse a container id that is not a window.
- `move_window` MUST move a window to the output named (default swampcy's) with
  `[con_id=<id>] move container to output <name>`, refusing a window or output that is not
  there and an output name other than 1 to 64 letters, digits, `_`, `.` and `-`. Moving one
  to swampcy's output MUST focus it; moving one away MUST, in the same command, focus again
  the window that had focus when that is another one on swampcy's output, and otherwise focus
  swampcy's output, so that seat0's focus never follows the window away.
- `launch` MUST run the command with `/bin/sh -c` in a new session, detached from swampcy,
  with output appended to `-app-log` (default `$XDG_RUNTIME_DIR/swampcy/apps.log`), and with
  `QT_LINUX_ACCESSIBILITY_ALWAYS_ON=1` and `ACCESSIBILITY_ENABLED=1` set. Before starting it,
  it MUST press a lone modifier (`Shift_L`) on its own keyboard, so that the seat has a live
  active keyboard: Chrome segfaults at start-up when the seat's last-used keyboard has gone,
  as it has whenever another swampcy session has exited. A command that starts Chrome,
  Chromium, Brave or Edge, by name or with `flatpak run`, after any `env` and variables set for it,
  MUST get `--force-renderer-accessibility` after the browser's name unless it already has it; Chrome
  154 otherwise shows AT-SPI only its frame. It SHOULD wait up to
  `wait_ms` (default 5000) for a window that was not there before, and report it, preferring
  one owned by the process it started. When the command's shell exits with an error before any
  new window appears, `launch` MUST return at once with a tool error holding the exit status
  and what the command wrote. It SHOULD then wait about half a second more, because
  a window appears before its first frame is drawn. A window that opened on another output
  (new windows open where seat0's focus is) MUST be moved to swampcy's output and focused.

### Acting as a person

- `click`, `move`, `drag`, `mouse_down`, `mouse_up`, `scroll`, `type`, `key`, `click_element`,
  `set_text`, `scroll_to` and `set_value` MUST accept `as_human`. A call acts as a person
  when its `as_human` is true; without one, when the site settings say so for the site its
  window shows; and with no setting for that site, when swampcy was started with `-as-human`.
  Otherwise, and always with `as_human: false`, it MUST act exactly as specified above.
- Everything specified in this section MUST go on and off together. Only `typos` on `type`
  is apart, and only for the one call.
- A call's window is the one at its point (the focused one when it is there, else a visible
  one), the one its element was found in, or for `type` and `key` the focused one. Its site
  is the host, with any port, of the address the window's showing web document gives AT-SPI
  (Chrome's `URI` attribute, Firefox's `DocURL`); a window that gives none has no site. A
  window's site MAY be remembered for 5 s while its title stays, and when the window does
  not answer, the site it last showed MUST be taken to be showing still.
- The site settings MUST be the JSON file `-sites` names (default
  `$XDG_CONFIG_HOME/swampcy/sites.json`; empty for no settings and no settings tools):
  `{"as_human": {"<site>": true|false}}`. A site is a host, in lower case without `www.`,
  with a port or without. A setting MUST hold for its host and that host's subdomains, on
  its port only when it names one; the longest site that covers a window's site decides, and
  `"*"` decides where none does, a window with no site included.
- The file MUST be read again whenever its size or modification time has changed, written
  by rename with mode 0600, and never written over while it does not parse. While it does
  not parse, the settings last read from it MUST stay in force.
- The file MAY hold `"limits": {"<site>": "allowed"|"read_only"|"blocked"}`, matched to sites as
  above, except that `"*"` does not hold for a window with no site. No tool MAY change them.
  On a `read_only` site every tool that acts MUST be refused but `move`, `scroll` and
  `scroll_to`. On a `blocked` one those MUST be refused too, and so MUST reading its window's
  widgets, and any picture or replay frame of a screen that shows it. `focus_window`,
  `move_window`, `close_window` and `launch` MUST always be let through, as the way out, and
  `mouse_up` MUST release in place where it may not move. The site MUST be asked of the
  browser afresh for each check. A limit that is none of the three makes the file one that
  does not parse; when no version of the file has parsed, acting MUST be refused.
- `site_settings` MUST say what holds for the site the focused window shows (or the `site`
  given) and which setting says so, list every setting, say what holds without one, and name
  the file. `set_site_settings` MUST set a site's switch from `as_human`, or with `remove`
  take its setting away, and MUST refuse both or neither. `site` MAY be a host, a URL, or `*`.
- The server's instructions MUST say what acting as a person changes, that it is kept per
  site and by which tools, and with `-as-human` that it is on where no setting says.
- As a person, the pointer MUST reach a point by motion from where it is: points about 8 ms
  apart along a curved path with tremor, taking longer the further and the smaller the
  target, staying on the output, and ending on the point exactly. The path MAY run past the
  point or stop short of it and then correct, except while a button is held for `drag` or
  `mouse_up`, where it MUST NOT.
- Where the pointer is MUST be taken from `$XDG_RUNTIME_DIR/swampcy/pointer-<seat>`, where
  every swampcy keeps the layout coordinates it last moved the seat's pointer to, when it
  leaves the input lock. When that is missing or not on this output, the pointer is first put
  somewhere in the middle half of the screen.
- As a person, `click` MUST land within 2 layout pixels of its point each way, pause before
  pressing, hold the button, and pause between the clicks of a double-click, each for a time
  drawn afresh. Its `modifiers`, and `scroll`'s, MUST go down one after another before the
  press and come up one after another after the release, with pauses between. `drag`,
  `mouse_down`, `mouse_up` and `move` MUST end on their points exactly, and `move` MUST NOT
  run past its point while a button `mouse_down` pressed is held.
- As a person, `scroll` MUST leave a pointer within 12 layout pixels of its point where it
  is, and MUST send its wheel clicks one at a time, a few close together and then a pause.
- As a person, `type` MUST press each key a drawn time after the one before and hold it for
  a drawn time, and `key` likewise. An unshifted character of the US keymap MAY go down
  while those before it are still held, but not while its own key is; every other key MUST
  go down with no other held. Shift and a shortcut's modifiers MUST go down a drawn time
  before their key and come up a drawn time after it. A cancelled call MUST stop with no key
  held.
- As a person, a character off the US keymap MUST be typed alone on a keymap of its own: an
  accented Latin letter on its unaccented letter's key, any other on evdev key 86
  (`IntlBackslash`), never on Escape's.
- As a person, `type` MAY make slips unless `typos` is false: a letter typed as a neighbouring
  key, or two letters swapped, followed by up to two more characters, then one BackSpace for
  each wrong or following character, then the right ones. What is left MUST be exactly the
  text. A slip MUST replace only a letter, MUST NOT happen in a text of fewer than four
  characters, and a BackSpace MUST NOT follow a newline or a tab. The result MUST say how
  many slips were made.
- As a person, `click_element` MUST click the widget with the pointer, at a point in the
  middle 60% of its bounds each way, unless `action` names an action. `set_text` MUST click
  the widget likewise, press ctrl+a unless the widget's text is empty, and type the text
  (BackSpace for an empty one), with slips unless `typos` is false. It MUST refuse a text
  with a line break or a tab, which typed would be Return or Tab, and say how else to enter it.
- As a person, `click_element`, `set_text` and `set_value` MUST first bring a widget whose
  centre is outside its window or the screen into view as `scroll_to` does, and MUST fail
  without clicking when it is still outside.
- As a person, `scroll_to` MUST put the pointer over the element's window when it is not
  there, and send wheel clicks, at most 6 before looking again, until the element's centre
  is in the middle half of the window's height (and within its width). When two turns in a
  row do not move the element, it MUST stop if the element's centre is in the window, and
  otherwise ask the app as `scroll_to` does without `as_human`, and say in the result that
  this was not as a person would.
- As a person, `set_value` MUST refuse a value outside the widget's range, do nothing when
  the widget has the value, and otherwise click the widget, on a track at least 40 pixels
  long at the point the value lies along it, and then press arrow keys (Right and Left, or
  Up and Down when those change nothing) until the value is reached or is within half a
  step. When the click appears to have changed nothing, it MUST first press one arrow key
  and read the value again. When at most 40 presses would not reach the value, it MUST set
  it as `set_value` does without `as_human`, and say in the result that this was not as a
  person would.
- In a `batch`, the pause after a step that acts as a person MUST be a person's (about 0.2 to 1.4 s)
  instead of 80 ms.
- `focus_window`, `move_window`, `close_window`, `launch` and the clipboard tools act the
  same either way.

### Accessibility

- With `-a11y` (the default), swampcy MUST set `org.a11y.Status.IsEnabled` on the session bus
  at start, and MUST still start when that fails.
- It MUST reach AT-SPI through the address `org.a11y.Bus.GetAddress` returns, dialling again
  when the connection drops. Every D-Bus call MUST have a timeout, so a hung app cannot hang a
  tool.
- When a window's application is not yet on the accessibility bus, swampcy SHOULD keep
  looking for about three seconds from when it first looked: apps register a moment after
  their window appears, and a window that never does, such as a terminal's, is waited for once.
  `find_elements` MUST search the other windows first, and wait only when nothing in them matches.
- A sway window's AT-SPI frame MUST be found by matching the application's D-Bus connection's
  process id to the window's, then the frame's name to the window's title. When no process
  matches, a frame whose name is the window's title MAY be used if it is the only one.
- An element's position MUST be its extents in window coordinates, less its frame's, plus
  the origin of the window's client area in sway's tree (the container's rect plus its
  window rect). Screen coordinates from AT-SPI MUST NOT be used.
- When the frame's extents are larger than that client area in both width and height, by
  at most 128 pixels each, the difference MUST be taken as a shadow the client draws
  around its window, the same on both sides, and half of it MUST be subtracted from each
  element's position. Chrome on Wayland does this even when tiled: its frame is its whole
  surface, 10 pixels larger on every side than the window sway places, and its elements'
  window coordinates count from that surface. A frame no larger than the client area MUST
  get no correction.
- Element references MUST be short (`e12`), and MUST be stable: the same element MUST get the
  same reference from every call.
- `accessibility_tree` MUST outline one window (default the focused one) depth-first, leave
  out elements that are not showing unless `all` is set. Inside a web document, a container
  that is not showing MUST still be looked into: a scrolled page's wrappers are off the screen
  while its text is on it. It MUST leave out, while keeping
  their children, unnamed generic containers (GTK 4's `generic` and `group` among them)
  without actions of their own, and text that repeats the name of the element shown above it.
  It MUST NOT list the actions toolkits give every element (`clipboard.`, `selection.`,
  `menu.`, `link.`, `text.`, and Chrome's `showContextMenu`, `clickAncestor` and `doDefault`),
  and MUST list at most six actions a line. An action whose name `GetActions` leaves empty,
  as Chrome's are, MUST be named by `GetName`. The application's other top-level children
  that are popups and showing (Chrome's bubbles and alerts, which are not windows in sway's
  tree) MUST be outlined before the window, marked as popups, and searched by `find_elements`. Each line MUST carry the
  reference, role, name, bounds, notable states, and actions. It MUST stop at `max_nodes`
  (default 400) and say so.
- `find_elements` MUST match case-insensitive substrings of name and role, in one window or
  all of them, and MUST refuse a query with neither. With `all` it MUST also match elements
  that are not showing, and say so of each.
- `scroll_to` MUST ask the element's app to scroll it to the top of its view
  (`Component.ScrollTo`), or anywhere in view when that is refused, and report where it then is.
- `set_value` MUST set `Value.CurrentValue` and report the value the element then has. The
  outline MUST show `value=current (min..max)` for an element with a value.
- `click_element` MUST perform the named action, or the first of click, press, activate,
  doDefault, toggle, jump, open, select, switch that the element offers. An element with
  none of them whose parent has the Selection interface MUST be selected through it. With
  `pointer`, or failing those, it MUST click the centre of the element's current bounds.
- Before the pointer clicks an element, or the wheel turns to bring one into view, a window
  that is not visible (behind another tab, or on another workspace) MUST be focused and waited
  for. The click MUST be refused when the window is on another output, when another window is
  drawn over the point, or when the point is outside its window and the app, asked to scroll
  to it, did not bring it in.
- After performing a `click` action in an application whose `ToolkitName` is GTK,
  `click_element` MUST wait 300 ms before it returns, holding the input lock, so that the
  click has landed and the next action cannot fall inside GTK's activation.
- `set_text` MUST use EditableText's `SetTextContents`; `get_text` MUST return at most 20,000
  characters of Text and say how many more there were. When Text is missing, blank, or only
  the placeholders of embedded elements (U+FFFC), it MUST return the whole name of an element
  whose name is its text (a heading, link, button, cell, list or menu item, tab, label or
  image), and MUST NOT return any other's, such as a field's label. An element with only
  placeholders and no such name MUST be refused, saying that its text is in the elements
  inside it.

### Replays

- With `-replay` (the default), after `click`, `click_element`, `key`, `type`, `scroll`,
  `drag`, `launch`, `set_text`, `mouse_down`, `mouse_up`, `set_value`, `scroll_to` or
  `close_window` succeeds, swampcy MUST queue a capture of its output, scaled
  so that it is `-replay-width` (default 640) pixels wide and never scaled up, taken about
  300 ms after the tool returns. The tool MUST NOT wait for that capture, and a capture
  that cannot be queued MUST be dropped. No other tool MAY capture a frame.
- Before such a tool acts, when the ring holds no frame from the last minute, swampcy MUST
  capture the output once as it is, so that a clip starts with the scene.
- Frames MUST be kept in memory only, in a ring of at most `-replay-frames` (default 40) that
  drops the oldest.
- `replay` MUST be offered only with `-replay`. It MUST wait for queued captures, then encode
  the ring's frames from the last 30 minutes, followed by three copies of the last, at `fps`
  frames a second (2 to 4, default 3). It MUST use `img2webp` when it is on PATH, and
  otherwise ffmpeg's `libwebp_anim`. If that fails, it MUST fall back to an ffmpeg GIF. It
  MUST return the clip's path, and MUST empty the ring unless `keep` is set. With no frames,
  it MUST return a tool error.
- A clip's `name` MUST be 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `-` and `_`, and MUST
  be refused otherwise. swampcy adds the extension (`.webp` or `.gif`). Without a name it
  MUST pick a random one.
- Clips MUST be written to `-replay-dir` (default `$XDG_STATE_HOME/swampcy/replays` when
  `XDG_STATE_HOME` is an absolute path, else `~/.local/state/swampcy/replays`). swampcy MUST
  create that directory with mode 0700, or set an existing one to 0700, and MUST write each
  clip with mode 0600 by renaming a temporary file into place. Frames written for an encoder
  MUST go in a 0700 temporary directory inside it, which MUST be removed after encoding.
- swampcy MUST delete clips older than `-replay-keep` (default seven days) when it starts and
  on each `replay`, and leftover frame directories older than an hour. It MUST NOT delete
  anything in the directory but files named like its clips (`<name>.webp`, `<name>.gif`) and
  its own `.frames-*` directories.
- swampcy MUST NOT log, send or upload a frame or a clip. It MAY log their count and size.

### Exposure and logging

- As an MCP server (no subcommand), swampcy MUST NOT open any network listener. Its protocol
  is stdin and stdout only. `swampcy web` is specified in [web.md](web.md).
- It MUST log to stderr: each tool's name, duration and error. It MUST NOT log tool
  arguments, which may hold typed text. The log of launched apps' output MUST NOT hold their
  commands either, and MUST be emptied at a launch that finds it over 8 MB.
- It MUST append a JSON line to `-action-log` (default `$XDG_STATE_HOME/swampcy/actions.jsonl`,
  mode 0600; empty for none) for each call of a tool that acts, a batch's steps included: the
  time, process id, tool, window id, app, site, result (`ok`, `failed` or `refused`) and
  duration. It MUST NOT hold arguments, window titles or error texts. Past 10 MB the file is
  renamed to end in `.1`, over the one before.

### Pausing

- While `$XDG_RUNTIME_DIR/swampcy/paused` exists, or cannot be looked for, every tool that acts
  MUST be refused, on every seat, and tools that only look MUST work. `swampcy pause` makes the
  file and `swampcy resume` removes it.
- A pause MUST stop a call under way or waiting for the input lock before its next motion, press
  or stroke, but for a `key` with `hold_ms`, which ends by itself. It MUST NOT keep a button or
  modifier from being released.
- `-version` MUST print the commit the binary was built from (Go's `vcs.revision`, else the
  module version) and exit.

### `swampcy doctor`

- `swampcy doctor` MUST check, and print a line each for: the session and sway's version, the
  output (`-output`) and a screenshot of it, the seat (`-seat`), the Wayland protocols swampcy
  uses, the accessibility bus, the programs it runs, and for `swampcy web` the codecs and the
  tailnet. Each MUST be `ok`, `warn` for what only some tools need, or `FAIL` for what swampcy
  cannot work without, and it MUST exit with status 1 when any is `FAIL`.
- It MUST NOT change anything. It MUST NOT create a pointer or keyboard: a keyboard that comes
  and goes can leave the seat without one.
- It MUST write the home directory as `~`, and MUST NOT print a login, host name, address or
  window title.

## Out of scope

- Starting or owning a session (swampcy attaches to one).
- Credential separation between the driven apps and the user running swampcy.
- Any compositor but sway.

## Running it

This section is guidance, not requirements. [`examples/`](../examples/) has a working set.

- Run sway as a user unit of its own, such as
  [`examples/swampcy-sway.service`](../examples/swampcy-sway.service): `WLR_BACKENDS=headless`
  and `WLR_RENDERER=pixman` for no GPU, `WLR_HEADLESS_OUTPUTS=2` for two desktops, and
  `Restart=on-failure`. swampcy attaches to it; it does not start sway.
- Give sway a configuration of its own, such as [`examples/sway.conf`](../examples/sway.conf),
  rather than the distribution's: no bar, no idle or lock, no keybindings. For the two
  desktops ([design.md](design.md#two-desktops-on-two-seats)) it puts `HEADLESS-1` at
  1280×800, scale 1, at the layout's origin with workspace 1, and `HEADLESS-2` to its right
  with workspace 2.
- Declare the seats in the configuration (`seat seat0 fallback true`, `seat owner fallback
  false`), never at run time: adding a seat to a running sway takes the devices off the
  others.
- Focus `HEADLESS-1` at start, since new windows open where seat0's focus is.
- Register the server with the agent, for example
  `claude mcp add --scope user swampcy -- swampcy`. Each agent session starts its own
  swampcy, so a new binary takes effect at the next session; restarting sway is never needed
  for that, and closes every app on it.
- Install grim, and `at-spi2-core` for the widget tools. `img2webp` (libwebp) or ffmpeg is
  needed only for `replay`, and tesseract, with the data for its languages, only for
  `find_text`. `swampcy doctor` says what is missing.
