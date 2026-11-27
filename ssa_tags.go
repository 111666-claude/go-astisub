package astisub

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// http://docs.aegisub.org/latest/ASS_Tags/
// https://github.com/libass/libass

// Override tags such as {\i1} or {\an8} are not part of the original SubStation Alpha
// specification: they come from its v4.00+ extension, which has no formal spec and is
// only documented by the implementations everyone follows: Aegisub and libass. A tag is
// made of a backslash, a name and its arguments, the arguments being either
// parenthesized or running until the next tag. Anything else inside the braces is a
// comment, which is why only the leading number or color of an argument is read:
// {\i1 this is ignored\b1}.

// SSA override tag regexps
var (
	ssaRegexpOverrideBlock      = regexp.MustCompile(`\{\s*\\[^}]*\}`)
	ssaRegexpOverrideColor      = regexp.MustCompile(`^(&H)?([0-9a-fA-F]+)`)
	ssaRegexpOverrideCoordinate = regexp.MustCompile(`[-+]?[0-9]*\.?[0-9]+`)
	ssaRegexpOverrideNumber     = regexp.MustCompile(`^[-+]?[0-9]*\.?[0-9]*`)
	ssaRegexpOverrideTag        = regexp.MustCompile(`\\([0-9]?[a-zA-Z]+)(\([^)]*\)|[^\\]*)`)
)

// ssaOverrideTag represents an override tag, e.g. `\an8` gives a tag named "an" with the
// arguments "8". A digit prefixes the name of the tags selecting one of the four colors,
// e.g. `\3a`.
type ssaOverrideTag struct {
	name string
	args string
}

// ssaOverridePart represents a piece of a text, either an override block or literal text
type ssaOverridePart struct {
	tags []ssaOverrideTag // set when the part is an override block
	text string           // set otherwise
}

// splitSSAOverrides splits a text into its literal parts and its override blocks, the
// tags of which are parsed
func splitSSAOverrides(t string) (o []ssaOverridePart) {
	var previous int
	for _, idxs := range ssaRegexpOverrideBlock.FindAllStringIndex(t, -1) {
		if idxs[0] > previous {
			o = append(o, ssaOverridePart{text: t[previous:idxs[0]]})
		}

		var tags []ssaOverrideTag
		for _, m := range ssaRegexpOverrideTag.FindAllStringSubmatch(t[idxs[0]+1:idxs[1]-1], -1) {
			tags = append(tags, ssaOverrideTag{name: m[1], args: strings.TrimSpace(m[2])})
		}
		o = append(o, ssaOverridePart{tags: tags})
		previous = idxs[1]
	}
	if previous < len(t) {
		o = append(o, ssaOverridePart{text: t[previous:]})
	}
	return
}

// applySRTOverrideTags updates the srt style attributes with the tags. The tags srt
// cannot represent (positioning, karaoke, animations, fonts, ...) are ignored
func applySRTOverrideTags(sa *StyleAttributes, tags []ssaOverrideTag) {
	for _, tag := range tags {
		switch tag.name {
		case "r": // reverts every tag
			*sa = StyleAttributes{}
		case "a", "an":
			sa.SRTPosition = ssaOverrideAlignment(tag, sa.SRTPosition)
		case "b":
			sa.SRTBold = ssaOverrideBool(tag.args, sa.SRTBold)
		case "i":
			sa.SRTItalics = ssaOverrideBool(tag.args, sa.SRTItalics)
		case "u":
			sa.SRTUnderline = ssaOverrideBool(tag.args, sa.SRTUnderline)
		case "c", "1c":
			sa.SRTColor = ssaOverrideColor(tag.args, sa.SRTColor)
		}
	}
}

// ssaOverrideAlignment parses an `\an8` argument and converts the legacy `\a` layout
func ssaOverrideAlignment(tag ssaOverrideTag, current byte) byte {
	v, err := strconv.Atoi(ssaRegexpOverrideNumber.FindString(tag.args))
	if err != nil {
		return current
	}
	if tag.name == "a" {
		switch v {
		case 1, 2, 3: // bottom row, same as the numpad one
		case 5, 6, 7: // top row, `\a5` is `\an7`
			v += 2
		case 9, 10, 11: // middle row, `\a9` is `\an4`
			v -= 5
		default:
			return current
		}
	}
	if v < 1 || v > 9 {
		return current
	}
	return byte(v)
}

// ssaOverrideBool parses an `\i1` argument, an invalid one leaving the attribute as it is
func ssaOverrideBool(args string, current bool) bool {
	v, err := strconv.Atoi(ssaRegexpOverrideNumber.FindString(args))
	if err != nil {
		return current
	}
	return v != 0
}

// ssaOverrideColor parses colors being written &Hbbggrr& in hexadecimal or as a plain decimal number
func ssaOverrideColor(args string, current *Color) *Color {
	var m = ssaRegexpOverrideColor.FindStringSubmatch(args)
	if m == nil {
		return current
	}
	var base = 10
	if m[1] != "" {
		base = 16
	}
	c, err := newColorFromSSAString(m[2], base)
	if err != nil {
		return current
	}
	return c
}

// SSAPosition represents the coordinates of a `\pos` override tag, in pixels
type SSAPosition struct {
	X, Y float64
}

// SSAMovement represents the trajectory of a `\move` override tag. The coordinates
// are in pixels and the times are relative to the start of the item. A zero EndAt
// means the tag carries no explicit time window: the movement then spans the whole
// item.
type SSAMovement struct {
	StartX, StartY float64
	EndX, EndY     float64
	StartAt        time.Duration
	EndAt          time.Duration
}

// ssaOverrideTagCoordinates extracts the numbers of a parenthesized tag argument
func ssaOverrideTagCoordinates(args string) (o []float64) {
	for _, s := range ssaRegexpOverrideCoordinate.FindAllString(args, -1) {
		var v, err = strconv.ParseFloat(s, 64)
		if err != nil {
			continue
		}
		o = append(o, v)
	}
	return
}

// newSSAPositionFromTag builds a position from a `\pos` tag
func newSSAPositionFromTag(t ssaOverrideTag) (*SSAPosition, error) {
	var c = ssaOverrideTagCoordinates(t.args)
	if len(c) < 2 {
		return nil, fmt.Errorf("astisub: \\pos tag %q has %d coordinates, expected 2", t.args, len(c))
	}
	return &SSAPosition{X: c[0], Y: c[1]}, nil
}

// newSSAMovementFromTag builds a movement from a `\move` tag
func newSSAMovementFromTag(t ssaOverrideTag) (*SSAMovement, error) {
	var c = ssaOverrideTagCoordinates(t.args)
	if len(c) != 4 && len(c) != 6 {
		return nil, fmt.Errorf("astisub: \\move tag %q has %d arguments, expected 4 or 6", t.args, len(c))
	}
	var m = &SSAMovement{StartX: c[0], StartY: c[1], EndX: c[2], EndY: c[3]}
	if len(c) == 6 {
		m.StartAt = time.Duration(c[4]) * time.Millisecond
		m.EndAt = time.Duration(c[5]) * time.Millisecond
		if m.EndAt <= m.StartAt {
			return nil, fmt.Errorf("astisub: \\move tag %q ends at %s before it starts at %s", t.args, m.EndAt, m.StartAt)
		}
	}
	return m, nil
}

// ssaLastOverrideTag returns the last tag of the effect carrying this name, the last
// one being the effective one when a tag is repeated
func ssaLastOverrideTag(effect, name string) *ssaOverrideTag {
	var o *ssaOverrideTag
	for _, part := range splitSSAOverrides(effect) {
		for idx := range part.tags {
			if part.tags[idx].name == name {
				var t = part.tags[idx]
				o = &t
			}
		}
	}
	return o
}

// SSAPosition returns the position carried by the `\pos` tag of the SSA effect, or
// nil when there is none
func (sa *StyleAttributes) SSAPosition() (*SSAPosition, error) {
	if sa == nil {
		return nil, nil
	}
	var t = ssaLastOverrideTag(sa.SSAEffect, "pos")
	if t == nil {
		return nil, nil
	}
	return newSSAPositionFromTag(*t)
}

// SSAMovement returns the movement carried by the `\move` tag of the SSA effect, or
// nil when there is none
func (sa *StyleAttributes) SSAMovement() (*SSAMovement, error) {
	if sa == nil {
		return nil, nil
	}
	var t = ssaLastOverrideTag(sa.SSAEffect, "move")
	if t == nil {
		return nil, nil
	}
	return newSSAMovementFromTag(*t)
}

// PositionAt returns the coordinates of the movement at a local time, i.e. relative
// to the start of the item. The coordinates hold the start of the trajectory before
// the movement window and its end after it, and are interpolated linearly within
// it. itemDuration is only used when the movement carries no explicit time window,
// in which case the window spans the whole item.
func (m SSAMovement) PositionAt(t, itemDuration time.Duration) (x, y float64, err error) {
	if t < 0 {
		err = fmt.Errorf("astisub: local time %s is negative", t)
		return
	}
	var start, end = m.StartAt, m.EndAt
	if end == 0 {
		if itemDuration <= 0 {
			err = fmt.Errorf("astisub: a positive item duration is needed to locate a movement without explicit time window, got %s", itemDuration)
			return
		}
		start, end = 0, itemDuration
	}
	switch {
	case t <= start:
		return m.StartX, m.StartY, nil
	case t >= end:
		return m.EndX, m.EndY, nil
	default:
		var r = float64(t-start) / float64(end-start)
		return m.StartX + r*(m.EndX-m.StartX), m.StartY + r*(m.EndY-m.StartY), nil
	}
}

// SSAPositionAt returns the coordinates of the text at a local time, i.e. relative
// to the start of the item: the interpolated coordinates of the `\move` tag when
// there is one, the coordinates of the `\pos` tag otherwise. itemDuration is only
// needed when the movement carries no explicit time window.
func (sa *StyleAttributes) SSAPositionAt(t, itemDuration time.Duration) (x, y float64, err error) {
	if t < 0 {
		err = fmt.Errorf("astisub: local time %s is negative", t)
		return
	}
	var m *SSAMovement
	if m, err = sa.SSAMovement(); err != nil {
		return
	}
	if m != nil {
		return m.PositionAt(t, itemDuration)
	}
	var p *SSAPosition
	if p, err = sa.SSAPosition(); err != nil {
		return
	}
	if p == nil {
		err = fmt.Errorf("astisub: the SSA effect carries neither a \\pos nor a \\move tag")
		return
	}
	return p.X, p.Y, nil
}

// ssaFormatCoordinate formats a tag coordinate, dropping the decimal part of integers
func ssaFormatCoordinate(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// args returns the tag arguments
func (p SSAPosition) args() string {
	return "(" + ssaFormatCoordinate(p.X) + "," + ssaFormatCoordinate(p.Y) + ")"
}

// args returns the tag arguments, the times being in milliseconds
func (m SSAMovement) args() string {
	var o = "(" + ssaFormatCoordinate(m.StartX) + "," + ssaFormatCoordinate(m.StartY) + "," +
		ssaFormatCoordinate(m.EndX) + "," + ssaFormatCoordinate(m.EndY)
	if m.EndAt > 0 {
		o += "," + strconv.FormatInt(m.StartAt.Milliseconds(), 10) + "," + strconv.FormatInt(m.EndAt.Milliseconds(), 10)
	}
	return o + ")"
}

// SetSSAPosition updates the `\pos` tag of the SSA effect, keeping the other tags
// and the text untouched. A nil position removes the tag.
func (sa *StyleAttributes) SetSSAPosition(p *SSAPosition) {
	if sa == nil {
		return
	}
	var args string
	if p != nil {
		args = p.args()
	}
	sa.SSAEffect = ssaSetOverrideTag(sa.SSAEffect, "pos", args)
}

// SetSSAMovement updates the `\move` tag of the SSA effect, keeping the other tags
// and the text untouched. A nil movement removes the tag.
func (sa *StyleAttributes) SetSSAMovement(m *SSAMovement) {
	if sa == nil {
		return
	}
	var args string
	if m != nil {
		args = m.args()
	}
	sa.SSAEffect = ssaSetOverrideTag(sa.SSAEffect, "move", args)
}

// ssaSetOverrideTag rewrites the tags carrying a name in an effect: the first one
// gets the given arguments and the others are removed, empty arguments removing
// them all. When the effect carries no such tag, it is added to the first override
// block, a new one being prepended when there is none. Everything else, tags and
// text alike, is kept as it is.
func ssaSetOverrideTag(effect, name, args string) string {
	// Locate the tags carrying the name within each override block
	var blocks = ssaRegexpOverrideBlock.FindAllStringIndex(effect, -1)
	var found bool
	var spans = make([][][]int, len(blocks))
	for i, idxs := range blocks {
		var content = effect[idxs[0]+1 : idxs[1]-1]
		for _, m := range ssaRegexpOverrideTag.FindAllStringSubmatchIndex(content, -1) {
			if content[m[2]:m[3]] == name {
				spans[i] = append(spans[i], []int{m[0], m[1]})
				found = true
			}
		}
	}

	// Loop through the blocks
	var o strings.Builder
	var previous int
	var done bool
	for i, idxs := range blocks {
		if len(spans[i]) == 0 {
			// The effect carries no such tag yet: add it to the first override block
			if !found && !done && len(args) > 0 {
				o.WriteString(effect[previous : idxs[0]+1])
				o.WriteString("\\" + name + args)
				previous = idxs[0] + 1
				done = true
			}
			continue
		}

		// Rewrite the block, replacing the first tag and removing the others
		o.WriteString(effect[previous:idxs[0]])
		var content = effect[idxs[0]+1 : idxs[1]-1]
		var b strings.Builder
		var offset int
		for j, span := range spans[i] {
			b.WriteString(content[offset:span[0]])
			if j == 0 && !done && len(args) > 0 {
				b.WriteString("\\" + name + args)
				done = true
			}
			offset = span[1]
		}
		b.WriteString(content[offset:])

		// Keep the block unless it is left empty
		if s := b.String(); strings.TrimSpace(s) != "" {
			o.WriteString("{")
			o.WriteString(s)
			o.WriteString("}")
		}
		previous = idxs[1]
	}
	o.WriteString(effect[previous:])

	// There is no override block at all: prepend a new one
	if !done && len(args) > 0 {
		return "{\\" + name + args + "}" + o.String()
	}
	return o.String()
}
