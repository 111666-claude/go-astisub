package astisub_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/asticode/go-astisub"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const ssaEventFormat = "Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text"

// readSSAEvent parses a single SSA dialogue line into subtitles
func readSSAEvent(t *testing.T, text string) *astisub.Subtitles {
	t.Helper()
	s, err := astisub.ReadFromSSA(bytes.NewReader([]byte("[Events]\n" + ssaEventFormat + "\n" +
		"Dialogue: 0,0:00:01.00,0:00:02.00,Default,,0,0,0,," + text + "\n")))
	require.NoError(t, err)
	return s
}

func TestSSAClipRectangleTranslate(t *testing.T) {
	// The acceptance case: rectangle (0,0,10,20) translated by (3,-2) becomes
	// (3,-2,13,18), and an inverse clip stays inverse.
	s := readSSAEvent(t, `{\an8\iclip(0,0,10,20)}glowing text`)
	li := s.Items[0].Lines[0].Items[0]

	c, err := li.SSAClip()
	require.NoError(t, err)
	require.NotNil(t, c)
	assert.True(t, c.Inverse)
	assert.Equal(t, astisub.SSARectangle{X1: 0, Y1: 0, X2: 10, Y2: 20}, c.Bounds())

	c.Translate(3, -2)
	require.NoError(t, li.SetSSAClip(c))

	c, err = li.SSAClip()
	require.NoError(t, err)
	assert.True(t, c.Inverse)
	assert.Equal(t, astisub.SSARectangle{X1: 3, Y1: -2, X2: 13, Y2: 18}, c.Bounds())
	assert.Equal(t, `\iclip(3,-2,13,18)`, c.String())

	// The unrelated override tag and the text are preserved on write
	w := &bytes.Buffer{}
	require.NoError(t, s.WriteToSSA(w))
	assert.Contains(t, w.String(), `{\an8\iclip(3,-2,13,18)}glowing text`)
}

func TestSSAClipDrawingScaleAndTranslate(t *testing.T) {
	// Vector clip with an explicit scale: effective bounds divide the stored
	// coordinates by 2^(scale-1).
	s := readSSAEvent(t, `{\clip(2,m 0 0 l 20 0 l 20 40 l 0 40)}glow`)
	li := s.Items[0].Lines[0].Items[0]

	c, err := li.SSAClip()
	require.NoError(t, err)
	require.NotNil(t, c)
	require.NotNil(t, c.Drawing)
	assert.Equal(t, 2, c.Drawing.Scale)
	assert.Equal(t, astisub.SSARectangle{X1: 0, Y1: 0, X2: 10, Y2: 20}, c.Bounds())

	// Uniform scaling anchored on the top-left corner
	require.NoError(t, c.Scale(2))
	assert.Equal(t, astisub.SSARectangle{X1: 0, Y1: 0, X2: 20, Y2: 40}, c.Bounds())

	// Translation moves the effective region by the exact requested amount
	c.Translate(3, -2)
	assert.Equal(t, astisub.SSARectangle{X1: 3, Y1: -2, X2: 23, Y2: 38}, c.Bounds())

	require.NoError(t, li.SetSSAClip(c))
	w := &bytes.Buffer{}
	require.NoError(t, s.WriteToSSA(w))
	// The tag stays a vector clip with its scale. The translation is applied in
	// stored coordinates (3,-2 in pixels becomes 6,-4 at scale 2), and the
	// contour keeps the same commands it was opened with.
	assert.Contains(t, w.String(), `{\clip(2,m 6 -4 l 46 -4 l 46 76 l 6 76)}`)
}

func TestSSAClipPreservesUnrelatedTagsAndText(t *testing.T) {
	s := readSSAEvent(t, `{\pos(400,570)\b1\clip(0,0,10,20)\i1}Hello {\i0}world`)

	var replaced int
	for _, line := range s.Items[0].Lines {
		for idx := range line.Items {
			c, err := line.Items[idx].SSAClip()
			require.NoError(t, err)
			if c == nil {
				continue
			}
			c.Translate(1, 1)
			require.NoError(t, line.Items[idx].SetSSAClip(c))
			replaced++
		}
	}
	require.Equal(t, 1, replaced)

	w := &bytes.Buffer{}
	require.NoError(t, s.WriteToSSA(w))
	out := w.String()
	assert.Contains(t, out, `{\pos(400,570)\b1\clip(1,1,11,21)\i1}Hello {\i0}world`)
}

func TestSSAClipRoundTripDoesNotLoseInformation(t *testing.T) {
	// Tags written in canonical form come back byte for byte
	for _, text := range []string{
		`{\clip(0,0,10,20)}text`,
		`{\an8\clip(1,m 50 0 b 100 0 100 100 50 100 b 0 100 0 0 50 0)}text`,
		`{\pos(400,570)\iclip(2,m 0 0 l 20 0 l 20 40 l 0 40)}text`,
	} {
		t.Run(text, func(t *testing.T) {
			s := readSSAEvent(t, text)
			w := &bytes.Buffer{}
			require.NoError(t, s.WriteToSSA(w))
			// Reading then writing without touching the clip keeps the tag content
			assert.True(t, strings.Contains(w.String(), text), "expected %q in output:\n%s", text, w.String())
		})
	}

	// Whitespace inside the parentheses is presentation, not information. An
	// unmodified line is written back verbatim, including its spacing; once the
	// clip is edited the tag is rendered canonically without losing geometry.
	s := readSSAEvent(t, `{\iclip( -1 , 2 , 3 , 4 )}text`)
	w := &bytes.Buffer{}
	require.NoError(t, s.WriteToSSA(w))
	assert.Contains(t, w.String(), `{\iclip( -1 , 2 , 3 , 4 )}text`)

	c, err := s.Items[0].Lines[0].Items[0].SSAClip()
	require.NoError(t, err)
	assert.True(t, c.Inverse)
	assert.Equal(t, astisub.SSARectangle{X1: -1, Y1: 2, X2: 3, Y2: 4}, c.Bounds())
	require.NoError(t, s.Items[0].Lines[0].Items[0].SetSSAClip(c))
	w = &bytes.Buffer{}
	require.NoError(t, s.WriteToSSA(w))
	assert.Contains(t, w.String(), `{\iclip(-1,2,3,4)}text`)

	// A second read of the canonical output yields the same geometry
	s2 := readSSAEvent(t, `{\iclip(-1,2,3,4)}text`)
	c2, err := s2.Items[0].Lines[0].Items[0].SSAClip()
	require.NoError(t, err)
	assert.Equal(t, c.Bounds(), c2.Bounds())
	assert.Equal(t, c.Inverse, c2.Inverse)
}

func TestSSAClipInvalidInputErrors(t *testing.T) {
	for _, text := range []string{
		`{\clip(0,0,10)}text`,       // not enough rectangle coordinates
		`{\clip(a,0,10,20)}text`,    // invalid coordinate
		`{\clip(0,0,-1,-2)}text`,    // inverted rectangle
		`{\clip(m 0 0 s 1 2 3 4)}t`, // unsupported spline command
		`{\clip(0,m 0 0 l 1 1)}t`,   // non-positive scale
	} {
		t.Run(text, func(t *testing.T) {
			s := readSSAEvent(t, text)
			_, err := s.Items[0].Lines[0].Items[0].SSAClip()
			assert.Error(t, err)
		})
	}

	// A line without any clip returns nil without error
	s := readSSAEvent(t, `{\an8}plain text`)
	c, err := s.Items[0].Lines[0].Items[0].SSAClip()
	require.NoError(t, err)
	assert.Nil(t, c)
}
