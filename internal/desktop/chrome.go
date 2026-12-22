package desktop

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// chromeBrowsers are the commands that start Chrome or a browser made from
// Chromium, and chromeFlatpaks the same browsers' Flatpak IDs.
var (
	chromeBrowsers = []string{"google-chrome", "google-chrome-stable", "google-chrome-beta", "google-chrome-unstable",
		"chromium", "chromium-browser", "chrome", "brave", "brave-browser", "brave-browser-stable",
		"microsoft-edge", "microsoft-edge-stable"}
	chromeFlatpaks = []string{"com.google.Chrome", "org.chromium.Chromium", "com.brave.Browser", "com.microsoft.Edge"}
)

var (
	shellWord  = regexp.MustCompile(`[^ \t]+`)
	assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=[^'"\\$` + "`" + `;&|()<>]*$`)
)

// withChromeA11y adds --force-renderer-accessibility to a command that starts
// Chrome or a browser made from Chromium. Without it Chrome 154 shows AT-SPI only
// its frame, even with ACCESSIBILITY_ENABLED=1, and the element tools see no page.
// It looks past variables set for the command, env and flatpak run; any other
// command is left as it is.
func withChromeA11y(command string) string {
	const flag = "--force-renderer-accessibility"
	if strings.Contains(command, flag) {
		return command
	}
	words := shellWord.FindAllStringIndex(command, -1)
	word := func(i int) string { return command[words[i][0]:words[i][1]] }
	i := 0
	for i < len(words) && (word(i) == "env" || word(i) == "exec" || assignment.MatchString(word(i))) {
		i++
	}
	if i >= len(words) {
		return command
	}
	browser := slices.Contains(chromeBrowsers, path.Base(word(i)))
	if !browser && path.Base(word(i)) == "flatpak" && i+1 < len(words) && word(i+1) == "run" {
		for i += 2; i < len(words) && strings.HasPrefix(word(i), "-"); i++ {
		}
		browser = i < len(words) && slices.Contains(chromeFlatpaks, word(i))
	}
	if !browser {
		return command
	}
	end := words[i][1]
	return command[:end] + " " + flag + command[end:]
}
