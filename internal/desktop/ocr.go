package desktop

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Reading the screen's text from its picture, for apps that tell the accessibility
// bus nothing: tesseract is run on a capture, as grim is run to make one, and the
// words come back with where they are.

// Word is a word read from a picture, with its place in it. Words with the same
// Line are on one line, in order.
type Word struct {
	Text string
	Rect Rect
	Line string
}

// Tesseract reads text with the tesseract program.
type Tesseract struct {
	Path string // "" for the one on PATH
	Lang string // its -l: "eng", or several as "eng+deu"
}

// OCRLang is what a language may look like: it goes on tesseract's command line.
var OCRLang = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\+[A-Za-z][A-Za-z0-9_]*)*$`)

// ocrTimeout bounds one reading; a full screen takes a second or two.
const ocrTimeout = 30 * time.Second

// Read returns the words in a PNG or JPEG picture.
func (t Tesseract) Read(ctx context.Context, img []byte) ([]Word, error) {
	ctx, cancel := context.WithTimeout(ctx, ocrTimeout)
	defer cancel()
	// Page segmentation 11 looks for text anywhere, in no order: a screen is not a page.
	cmd := exec.CommandContext(ctx, cmp.Or(t.Path, "tesseract"), "stdin", "stdout", "-l", cmp.Or(t.Lang, "eng"), "--psm", "11", "tsv")
	cmd.Stdin = bytes.NewReader(img)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("tesseract: %w: %s", err, clip(stderr.String(), 300))
	}
	return parseTSV(out.String()), nil
}

// ocrSure is the confidence, of 100, below which a word is taken for a picture.
const ocrSure = 30

// parseTSV reads tesseract's table: level, page, block, paragraph, line, word,
// left, top, width, height, confidence, text. Words are level 5.
func parseTSV(s string) []Word {
	var out []Word
	for row := range strings.Lines(s) {
		f := strings.SplitN(strings.TrimRight(row, "\r\n"), "\t", 12)
		if len(f) < 12 || f[0] != "5" || strings.TrimSpace(f[11]) == "" {
			continue
		}
		var n [4]int
		bad := false
		for i := range n {
			v, err := strconv.Atoi(f[6+i])
			n[i], bad = v, bad || err != nil
		}
		if conf, err := strconv.ParseFloat(f[10], 64); bad || err != nil || conf < ocrSure {
			continue
		}
		out = append(out, Word{Text: strings.TrimSpace(f[11]), Rect: Rect{X: n[0], Y: n[1], Width: n[2], Height: n[3]}, Line: strings.Join(f[1:5], ".")})
	}
	return out
}

func union(a, b Rect) Rect {
	x, y := min(a.X, b.X), min(a.Y, b.Y)
	return Rect{X: x, Y: y, Width: max(a.X+a.Width, b.X+b.Width) - x, Height: max(a.Y+a.Height, b.Y+b.Height) - y}
}

// phrase is a run of words on one line, and where it is.
type phrase struct {
	text string
	rect Rect
}

// phrases finds want in the lines words make, ignoring case and how it is spaced,
// each time with the whole words it touches; with want empty, every line.
func phrases(words []Word, want string) []phrase {
	want = strings.ToLower(strings.Join(strings.Fields(want), " "))
	var out []phrase
	for len(words) > 0 {
		n := 1
		for n < len(words) && words[n].Line == words[0].Line {
			n++
		}
		line := words[:n]
		words = words[n:]
		var b strings.Builder
		ends := make([]int, n) // where each word ends in the line's text
		for i, w := range line {
			if i > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(strings.ToLower(w.Text))
			ends[i] = b.Len()
		}
		take := func(from, to int) { // the words that bytes from..to of the text touch
			var p phrase
			start := 0
			for i, w := range line {
				if start < to && ends[i] > from {
					if p.text == "" {
						p = phrase{w.Text, w.Rect}
					} else {
						p = phrase{p.text + " " + w.Text, union(p.rect, w.Rect)}
					}
				}
				start = ends[i] + 1
			}
			out = append(out, p)
		}
		s := b.String()
		if want == "" {
			take(0, len(s))
			continue
		}
		for at := 0; ; {
			i := strings.Index(s[at:], want)
			if i < 0 {
				break
			}
			take(at+i, at+i+len(want))
			at += i + len(want)
		}
	}
	return out
}

type findTextArgs struct {
	Text   string `json:"text,omitempty" jsonschema:"text to look for, in any case, within one line; without it, every line is listed"`
	X      int    `json:"x,omitempty" jsonschema:"left edge of the part of the screen to read, in screenshot pixels"`
	Y      int    `json:"y,omitempty" jsonschema:"its top edge"`
	Width  int    `json:"width,omitempty" jsonschema:"its width; without width and height, the whole screen is read"`
	Height int    `json:"height,omitempty" jsonschema:"its height"`
	Limit  int    `json:"limit,omitempty" jsonschema:"most matches to return, default 50"`
}

// A screen's text is small for tesseract, which is made for scanned pages: it is
// read enlarged ocrScale times, with at most ocrMaxEdge pixels on the long edge.
const (
	ocrScale   = 2.5
	ocrMaxEdge = 4000
)

func (d *Desktop) findText(ctx context.Context, in findTextArgs) (*mcp.CallToolResult, error) {
	g, err := d.geometry()
	if err != nil {
		return nil, err
	}
	r := g.Layout
	if in.Width != 0 || in.Height != 0 || in.X != 0 || in.Y != 0 {
		if in.Width <= 0 || in.Height <= 0 {
			return nil, errors.New("give the part of the screen to read as x, y, width and height, or none of them")
		}
		if r, err = g.RectToLayout(Rect{X: in.X, Y: in.Y, Width: in.Width, Height: in.Height}); err != nil {
			return nil, err
		}
	}
	scale := min(ocrScale, float64(ocrMaxEdge)/float64(max(r.Width, r.Height)))
	img, _, err := d.Screen.Capture(ctx, &r, scale)
	if err != nil {
		return nil, err
	}
	words, err := d.ReadText(ctx, img)
	if err != nil {
		return nil, err
	}
	found := phrases(words, in.Text)
	if len(found) == 0 {
		if in.Text == "" {
			return text("No text could be read there."), nil
		}
		return text("%q was not read on the screen (%d words were). Letters may have been misread: try a shorter part of it, zoom, or find_text with no text to list what was.", in.Text, len(words)), nil
	}
	limit := cmp.Or(max(in.Limit, 0), 50)
	var b strings.Builder
	for i, p := range found {
		if i == limit {
			fmt.Fprintf(&b, "… %d more\n", len(found)-limit)
			break
		}
		at := func(v int) int { return int(math.Round(float64(v) / scale)) }
		s := g.ToShot(Rect{X: r.X + at(p.rect.X), Y: r.Y + at(p.rect.Y), Width: at(p.rect.Width), Height: at(p.rect.Height)})
		fmt.Fprintf(&b, "%q (%d,%d %dx%d) centre %d,%d\n", p.text, s.X, s.Y, s.Width, s.Height, s.X+s.Width/2, s.Y+s.Height/2)
	}
	return text("%s", b.String()), nil
}
