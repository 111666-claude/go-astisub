package astisub

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// ASS clipping tags come in two shapes:
//   - \clip(x1,y1,x2,y2) and \iclip(x1,y1,x2,y2) clip the line to a rectangle,
//     \iclip keeping the part outside of it instead of inside it
//   - \clip(scale, m x y l x y ...) describes the region with the same vector
//     drawing commands as \p, optionally prefixed with an integer scale. At scale
//     n every coordinate is rendered divided by 2^(n-1), scale 1 (the default when
//     the argument is omitted) mapping coordinates one-to-one to pixels.
//
// References:
// http://docs.aegisub.org/latest/ASS_Tags/
// https://github.com/libass/libass

// SSA clip tag regexps. A clip argument never contains closing parentheses, which
// makes the tag boundary unambiguous even inside an override block.
var (
	ssaRegexpSSAClipInBlock = regexp.MustCompile(`\\[iI]?[cC][lL][iI][pP]\([^)]*\)`)
	ssaRegexpSSAClipTag     = regexp.MustCompile(`^\\([iI])?[cC][lL][iI][pP]\((.*)\)$`)
)

// SSADrawing commands supported by a vector clip. The visual clipping tools of
// Aegisub only emit those: m/n move the cursor, l draws a line and b draws a
// cubic Bézier curve. The spline commands s, p and c are rejected on parse so a
// region relying on them is never transformed incorrectly.
const (
	SSADrawingCommandMove        = "m" // move the cursor, closing any open contour
	SSADrawingCommandMoveNoClose = "n" // move the cursor without closing the current contour
	SSADrawingCommandLine        = "l" // draw a straight line
	SSADrawingCommandCubicBezier = "b" // draw a cubic Bézier curve
)

// SSAClip represents the region of an ASS \clip or \iclip override tag
type SSAClip struct {
	// Inverse is true for \iclip: the part of the line outside of the region is
	// visible instead of the part inside it.
	Inverse bool

	// Rectangle is set for the \clip(x1,y1,x2,y2) form and nil for a vector clip.
	Rectangle *SSARectangle

	// Drawing is set for the vector form \clip(scale, commands) and nil for a
	// rectangular clip.
	Drawing *SSADrawing
}

// SSARectangle represents the coordinates of a rectangular clip, in script
// resolution pixels. X2 >= X1 and Y2 >= Y1.
type SSARectangle struct {
	X1, Y1, X2, Y2 float64
}

// SSADrawing represents the vector drawing of a vector clip
type SSADrawing struct {
	// Scale is the integer scale argument of the tag, 1 when it was omitted. The
	// effective coordinates are the stored ones divided by 2^(Scale-1).
	Scale int

	// ExplicitScale reports whether the scale was present in the source tag. It
	// only matters when Scale equals 1, the ASS default: keeping it lets an
	// unmodified clip be written back byte for byte.
	ExplicitScale bool

	// Commands are the drawing commands in their original order.
	Commands []SSADrawingCommand
}

// SSADrawingCommand represents a single command of a vector drawing. Cubic
// Bézier curves ("b") carry six coordinates, the other supported commands two.
type SSADrawingCommand struct {
	Name string
	X    []float64
	Y    []float64
}

// ParseSSAClip parses the \clip or \iclip tag of an override block, e.g.
// `{\an8\clip(0,0,10,20)}`. An error is returned when the block has no clip tag
// or when its coordinates or drawing commands are not valid.
func ParseSSAClip(block string) (*SSAClip, error) {
	var m = ssaRegexpSSAClipTag.FindStringSubmatch(ssaRegexpSSAClipInBlock.FindString(block))
	if m == nil {
		return nil, fmt.Errorf("astisub: no \\clip or \\iclip tag found in %q", block)
	}
	return parseSSAClipArgs(m[1] != "", m[2])
}

// parseSSAClipArgs builds a clip from its tag name marker and the content of its
// parentheses
func parseSSAClipArgs(inverse bool, args string) (c *SSAClip, err error) {
	c = &SSAClip{Inverse: inverse}

	// Four comma-separated numbers make a rectangular clip, anything else a
	// vector drawing. A vector clip with an explicit scale also has commas in it,
	// so the rectangle is only kept when all four parts are plain numbers.
	var parts = strings.Split(args, ",")
	if len(parts) == 4 {
		var coords [4]float64
		var rectangle = true
		for idx, part := range parts {
			v, err := parseSSAClipNumber(strings.TrimSpace(part))
			if err != nil {
				rectangle = false
				break
			}
			coords[idx] = v
		}
		if rectangle {
			var r = &SSARectangle{X1: coords[0], Y1: coords[1], X2: coords[2], Y2: coords[3]}
			if r.X2 < r.X1 || r.Y2 < r.Y1 {
				return nil, fmt.Errorf("astisub: invalid rectangle clip %s: x2 and y2 must be greater than or equal to x1 and y1", r.assString())
			}
			c.Rectangle = r
			return c, nil
		}
	}

	var d *SSADrawing
	if d, err = parseSSADrawing(args); err != nil {
		return nil, err
	}
	c.Drawing = d
	return c, nil
}

// parseSSADrawing parses the optional scale argument and the drawing commands of
// a vector clip
func parseSSADrawing(args string) (d *SSADrawing, err error) {
	d = &SSADrawing{Scale: 1}

	// Tokenize once: every token is either a one-letter command or a number. A
	// command directly followed by a coordinate (e.g. "m0 0") is split since ASS
	// drawings make the separator between a command and its first point optional.
	var tokens []string
	var start = -1
	var isLetter = func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
	}
	flush := func(end int) {
		if start < 0 {
			return
		}
		tokens = append(tokens, args[start:end])
		start = -1
	}
	var previous rune
	for idx, r := range args {
		switch {
		case r == ' ' || r == '\t' || r == ',':
			flush(idx)
		case isLetter(r):
			// A command letter always starts a token of its own, splitting it from
			// a coordinate glued to it or from the previous command letter.
			flush(idx)
			tokens = append(tokens, args[idx:idx+1])
		default:
			if start < 0 || isLetter(previous) {
				flush(idx)
				start = idx
			}
		}
		previous = r
	}
	flush(len(args))
	if len(tokens) == 0 {
		return nil, fmt.Errorf("astisub: vector clip has no drawing commands")
	}

	// The first token is the integer scale argument when it is a number followed
	// by a drawing command rather than coordinates.
	var pos int
	if _, err = strconv.Atoi(tokens[0]); err == nil && len(tokens) > 1 && isSSADrawingCommandName(tokens[1]) {
		var scale int
		if scale, err = strconv.Atoi(tokens[0]); err != nil {
			return nil, fmt.Errorf("astisub: parsing vector clip scale %q failed: %w", tokens[0], err)
		}
		if scale < 1 {
			return nil, fmt.Errorf("astisub: vector clip scale %d must be greater than or equal to 1", scale)
		}
		d.Scale = scale
		d.ExplicitScale = true
		pos = 1
	}

	// Parse the commands, each of them introducing a fixed number of coordinates.
	var started bool
	for pos < len(tokens) {
		var name = strings.ToLower(tokens[pos])
		if !isSSADrawingCommandName(name) {
			return nil, fmt.Errorf("astisub: unsupported vector clip drawing command %q (only m, n, l and b are supported)", tokens[pos])
		}
		var n = 2
		if name == SSADrawingCommandCubicBezier {
			n = 6
		}
		pos++
		if pos+n > len(tokens) {
			return nil, fmt.Errorf("astisub: drawing command %q expects %d coordinates", name, n)
		}

		var cmd = SSADrawingCommand{Name: name}
		for idx := 0; idx < n; idx++ {
			var v float64
			if v, err = parseSSAClipNumber(tokens[pos]); err != nil {
				return nil, fmt.Errorf("astisub: parsing coordinate %q of drawing command %q failed: %w", tokens[pos], name, err)
			}
			if idx%2 == 0 {
				cmd.X = append(cmd.X, v)
			} else {
				cmd.Y = append(cmd.Y, v)
			}
			pos++
		}

		// A drawing starts with a move, another move implicitly closes the
		// contour opened by the previous one.
		switch name {
		case SSADrawingCommandMove, SSADrawingCommandMoveNoClose:
			if !started && name != SSADrawingCommandMove {
				return nil, fmt.Errorf("astisub: vector clip must start with an %q command", SSADrawingCommandMove)
			}
			started = true
		}
		d.Commands = append(d.Commands, cmd)
	}
	if !started {
		return nil, fmt.Errorf("astisub: vector clip must start with an %q command", SSADrawingCommandMove)
	}
	return d, nil
}

// isSSADrawingCommandName reports whether s is one of the supported commands
func isSSADrawingCommandName(s string) bool {
	switch strings.ToLower(s) {
	case SSADrawingCommandMove, SSADrawingCommandMoveNoClose, SSADrawingCommandLine, SSADrawingCommandCubicBezier:
		return true
	}
	return false
}

// parseSSAClipNumber parses a finite clip coordinate. NaN and the infinities are
// not legal ASS coordinates.
func parseSSAClipNumber(s string) (v float64, err error) {
	if v, err = strconv.ParseFloat(s, 64); err != nil {
		return v, err
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("astisub: %q is not a finite coordinate", s)
	}
	return v, nil
}

// Bounds returns the axis-aligned bounding box of the clip in script resolution
// pixels, the drawing scale being applied to its coordinates. The zero value of
// SSAClip has empty bounds.
func (c SSAClip) Bounds() (r SSARectangle) {
	if c.Rectangle != nil {
		return *c.Rectangle
	}
	if c.Drawing == nil {
		return r
	}

	var factor = c.drawingScaleFactor()
	var first = true
	for _, cmd := range c.Drawing.Commands {
		for idx := range cmd.X {
			var x, y = cmd.X[idx] / factor, cmd.Y[idx] / factor
			if first {
				r.X1, r.Y1, r.X2, r.Y2 = x, y, x, y
				first = false
				continue
			}
			r.X1 = math.Min(r.X1, x)
			r.Y1 = math.Min(r.Y1, y)
			r.X2 = math.Max(r.X2, x)
			r.Y2 = math.Max(r.Y2, y)
		}
	}
	return r
}

// Translate moves the clip by (dx, dy) pixels in script resolution. The drawing
// scale, if any, is applied to the offset so the region moves by exactly the
// requested amount.
func (c *SSAClip) Translate(dx, dy float64) {
	if c.Rectangle != nil {
		c.Rectangle.X1 += dx
		c.Rectangle.Y1 += dy
		c.Rectangle.X2 += dx
		c.Rectangle.Y2 += dy
		return
	}
	if c.Drawing == nil {
		return
	}

	var factor = c.drawingScaleFactor()
	var ox, oy = dx * factor, dy * factor
	for idx := range c.Drawing.Commands {
		for p := range c.Drawing.Commands[idx].X {
			c.Drawing.Commands[idx].X[p] += ox
			c.Drawing.Commands[idx].Y[p] += oy
		}
	}
}

// Scale multiplies the clip dimensions by factor, keeping its top-left corner
// anchored. A factor of 1 leaves the clip untouched and a non-positive factor
// returns an error. Drawing coordinates are rounded back to integers since ASS
// drawings only accept integer coordinates; the drawing scale itself is kept so
// the effective region stays scaled by the requested factor.
func (c *SSAClip) Scale(factor float64) error {
	if factor <= 0 || math.IsNaN(factor) || math.IsInf(factor, 0) {
		return fmt.Errorf("astisub: clip scale factor %v must be a finite positive number", factor)
	}
	if c.Rectangle != nil {
		var x1, y1 = c.Rectangle.X1, c.Rectangle.Y1
		c.Rectangle.X2 = x1 + (c.Rectangle.X2-x1)*factor
		c.Rectangle.Y2 = y1 + (c.Rectangle.Y2-y1)*factor
		return nil
	}
	if c.Drawing == nil {
		return nil
	}

	for idx := range c.Drawing.Commands {
		for p := range c.Drawing.Commands[idx].X {
			c.Drawing.Commands[idx].X[p] = math.Round(c.Drawing.Commands[idx].X[p] * factor)
			c.Drawing.Commands[idx].Y[p] = math.Round(c.Drawing.Commands[idx].Y[p] * factor)
		}
	}
	return nil
}

// drawingScaleFactor returns the factor by which stored drawing coordinates are
// divided to get their effective script resolution position: 2^(Scale-1).
func (c SSAClip) drawingScaleFactor() float64 {
	if c.Drawing == nil || c.Drawing.Scale <= 1 {
		return 1
	}
	return math.Pow(2, float64(c.Drawing.Scale-1))
}

// String renders the clip as a legal ASS tag, e.g. `\clip(0,0,10,20)` or
// `\iclip(m 0 0 l 10 0 l 10 20 l 0 20)`. A zero-value clip renders as an empty
// rectangular clip.
func (c SSAClip) String() string {
	var args string
	switch {
	case c.Rectangle != nil:
		args = c.Rectangle.assString()
	case c.Drawing != nil:
		args = c.Drawing.assString()
	}
	if c.Inverse {
		return `\iclip(` + args + `)`
	}
	return `\clip(` + args + `)`
}

// assString renders a rectangle as comma-separated ASS coordinates
func (r SSARectangle) assString() string {
	return strings.Join([]string{
		formatSSAClipNumber(r.X1),
		formatSSAClipNumber(r.Y1),
		formatSSAClipNumber(r.X2),
		formatSSAClipNumber(r.Y2),
	}, ",")
}

// assString renders a drawing back to ASS command syntax. The scale is only
// emitted when different from 1 (the ASS default) or when it was explicit in
// the source tag.
func (d SSADrawing) assString() string {
	var b strings.Builder
	if d.Scale != 1 || d.ExplicitScale {
		b.WriteString(strconv.Itoa(d.Scale))
		b.WriteString(",")
	}
	for idx, cmd := range d.Commands {
		if idx > 0 {
			b.WriteString(" ")
		}
		b.WriteString(cmd.Name)
		for p := range cmd.X {
			b.WriteString(" ")
			b.WriteString(formatSSAClipNumber(cmd.X[p]))
			b.WriteString(" ")
			b.WriteString(formatSSAClipNumber(cmd.Y[p]))
		}
	}
	return b.String()
}

// formatSSAClipNumber renders a coordinate without an exponent, keeping integer
// values integer so a clip that was not transformed round-trips byte for byte.
func formatSSAClipNumber(v float64) string {
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// ReplaceSSAClipInBlock replaces the \clip or \iclip tag of an override block
// with the rendering of c, leaving the other tags and any comments untouched.
// An error is returned when block contains no clip tag.
func ReplaceSSAClipInBlock(block string, c *SSAClip) (string, error) {
	if c == nil {
		return "", fmt.Errorf("astisub: cannot replace a clip with a nil clip")
	}
	var loc = ssaRegexpSSAClipInBlock.FindStringIndex(block)
	if loc == nil {
		return "", fmt.Errorf("astisub: no \\clip or \\iclip tag found in %q", block)
	}
	return block[:loc[0]] + c.String() + block[loc[1]:], nil
}

// ReplaceSSAClipInText replaces every \clip or \iclip tag found in an ASS line
// text (override blocks included) with the rendering of c. An error is returned
// when the text contains no clip tag.
func ReplaceSSAClipInText(text string, c *SSAClip) (string, error) {
	if c == nil {
		return "", fmt.Errorf("astisub: cannot replace a clip with a nil clip")
	}
	var locs = ssaRegexpSSAClipInBlock.FindAllStringIndex(text, -1)
	if len(locs) == 0 {
		return "", fmt.Errorf("astisub: no \\clip or \\iclip tag found in %q", text)
	}
	var b strings.Builder
	var previous int
	for _, loc := range locs {
		b.WriteString(text[previous:loc[0]])
		b.WriteString(c.String())
		previous = loc[1]
	}
	b.WriteString(text[previous:])
	return b.String(), nil
}

// SSAClip returns the clip carried by the line item's inline style override
// block. It returns nil without error when the item has no clip tag.
func (li LineItem) SSAClip() (*SSAClip, error) {
	if li.InlineStyle == nil || li.InlineStyle.SSAEffect == "" {
		return nil, nil
	}
	if !ssaRegexpSSAClipInBlock.MatchString(li.InlineStyle.SSAEffect) {
		return nil, nil
	}
	return ParseSSAClip(li.InlineStyle.SSAEffect)
}

// SetSSAClip replaces the clip of the line item's inline style override block,
// preserving its other tags. An error is returned when the item has no clip tag
// to replace.
func (li *LineItem) SetSSAClip(c *SSAClip) error {
	if li.InlineStyle == nil || li.InlineStyle.SSAEffect == "" {
		return fmt.Errorf("astisub: line item has no override block to update")
	}
	block, err := ReplaceSSAClipInBlock(li.InlineStyle.SSAEffect, c)
	if err != nil {
		return err
	}
	li.InlineStyle.SSAEffect = block
	return nil
}
