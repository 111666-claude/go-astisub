package astisub

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSSAClipRectangle(t *testing.T) {
	for _, v := range []struct {
		block    string
		expected *SSAClip
	}{
		{
			block: `{\an8\clip(0,0,10,20)}`,
			expected: &SSAClip{
				Rectangle: &SSARectangle{X1: 0, Y1: 0, X2: 10, Y2: 20},
			},
		},
		{
			block: `{\iclip( -1 , 2 , 3.5 , 4 )}`,
			expected: &SSAClip{
				Inverse:   true,
				Rectangle: &SSARectangle{X1: -1, Y1: 2, X2: 3.5, Y2: 4},
			},
		},
	} {
		t.Run(v.block, func(t *testing.T) {
			c, err := ParseSSAClip(v.block)
			require.NoError(t, err)
			assert.Equal(t, v.expected, c)
		})
	}
}

func TestParseSSAClipDrawing(t *testing.T) {
	// No explicit scale: defaults to 1, m starts the contour and l repeats itself
	c, err := ParseSSAClip(`{\clip(m 0 0 l 10 0 l 10 20 l 0 20)}`)
	require.NoError(t, err)
	require.Nil(t, c.Rectangle)
	require.NotNil(t, c.Drawing)
	assert.False(t, c.Inverse)
	assert.Equal(t, 1, c.Drawing.Scale)
	assert.Equal(t, []SSADrawingCommand{
		{Name: "m", X: []float64{0}, Y: []float64{0}},
		{Name: "l", X: []float64{10}, Y: []float64{0}},
		{Name: "l", X: []float64{10}, Y: []float64{20}},
		{Name: "l", X: []float64{0}, Y: []float64{20}},
	}, c.Drawing.Commands)

	// Explicit scale and cubic Bézier curves
	c, err = ParseSSAClip(`{\iclip(2,m 50 0 b 100 0 100 100 50 100 b 0 100 0 0 50 0)}`)
	require.NoError(t, err)
	assert.True(t, c.Inverse)
	require.NotNil(t, c.Drawing)
	assert.Equal(t, 2, c.Drawing.Scale)
	assert.Equal(t, []SSADrawingCommand{
		{Name: "m", X: []float64{50}, Y: []float64{0}},
		{Name: "b", X: []float64{100, 100, 50}, Y: []float64{0, 100, 100}},
		{Name: "b", X: []float64{0, 0, 50}, Y: []float64{100, 0, 0}},
	}, c.Drawing.Commands)

	// Commands without separators and uppercase names are legal ASS syntax
	c, err = ParseSSAClip(`{\clip(M0 0L10 0N5 5)}`)
	require.NoError(t, err)
	assert.Equal(t, []SSADrawingCommand{
		{Name: "m", X: []float64{0}, Y: []float64{0}},
		{Name: "l", X: []float64{10}, Y: []float64{0}},
		{Name: "n", X: []float64{5}, Y: []float64{5}},
	}, c.Drawing.Commands)
}

func TestSSAClipBounds(t *testing.T) {
	// Rectangle bounds are the rectangle itself
	c, err := ParseSSAClip(`{\clip(0,0,10,20)}`)
	require.NoError(t, err)
	assert.Equal(t, SSARectangle{X1: 0, Y1: 0, X2: 10, Y2: 20}, c.Bounds())

	// Drawing bounds at scale 1 span every command point, including control ones
	c, err = ParseSSAClip(`{\clip(m 5 6 l 10 0 l 10 20 l 0 20)}`)
	require.NoError(t, err)
	assert.Equal(t, SSARectangle{X1: 0, Y1: 0, X2: 10, Y2: 20}, c.Bounds())

	// At scale 2 the effective coordinates are halved
	c, err = ParseSSAClip(`{\clip(2,m 20 0 l 40 0 l 40 40 l 20 40)}`)
	require.NoError(t, err)
	assert.Equal(t, SSARectangle{X1: 10, Y1: 0, X2: 20, Y2: 20}, c.Bounds())
}

func TestSSAClipTranslate(t *testing.T) {
	// Rectangle (0,0,10,20) translated by (3,-2) becomes (3,-2,13,18) and keeps
	// its inverse marker
	c, err := ParseSSAClip(`{\iclip(0,0,10,20)}`)
	require.NoError(t, err)
	c.Translate(3, -2)
	assert.Equal(t, &SSARectangle{X1: 3, Y1: -2, X2: 13, Y2: 18}, c.Rectangle)
	assert.True(t, c.Inverse)
	assert.Equal(t, `\iclip(3,-2,13,18)`, c.String())

	// Drawing translation offsets every stored point by the same amount at scale 1
	c, err = ParseSSAClip(`{\clip(m 0 0 l 10 0 l 10 20 l 0 20)}`)
	require.NoError(t, err)
	c.Translate(3, -2)
	assert.Equal(t, SSARectangle{X1: 3, Y1: -2, X2: 13, Y2: 18}, c.Bounds())
	assert.Equal(t, `\clip(m 3 -2 l 13 -2 l 13 18 l 3 18)`, c.String())

	// At scale 2 the offset is multiplied by 2 so the effective move is unchanged
	c, err = ParseSSAClip(`{\clip(2,m 0 0 l 20 0 l 20 40 l 0 40)}`)
	require.NoError(t, err)
	c.Translate(3, -2)
	assert.Equal(t, SSARectangle{X1: 3, Y1: -2, X2: 13, Y2: 18}, c.Bounds())
	assert.Equal(t, `\clip(2,m 6 -4 l 26 -4 l 26 36 l 6 36)`, c.String())
}

func TestSSAClipScale(t *testing.T) {
	// Uniform scale anchored on the top-left corner
	c, err := ParseSSAClip(`{\clip(0,0,10,20)}`)
	require.NoError(t, err)
	require.NoError(t, c.Scale(2))
	assert.Equal(t, SSARectangle{X1: 0, Y1: 0, X2: 20, Y2: 40}, c.Bounds())
	assert.Equal(t, `\clip(0,0,20,40)`, c.String())

	// A translated rectangle keeps its anchor
	c, err = ParseSSAClip(`{\clip(2,4,12,24)}`)
	require.NoError(t, err)
	require.NoError(t, c.Scale(0.5))
	assert.Equal(t, &SSARectangle{X1: 2, Y1: 4, X2: 7, Y2: 14}, c.Rectangle)

	// Drawing points are scaled and rounded back to integers, the scale factor
	// of the tag itself is preserved
	c, err = ParseSSAClip(`{\clip(2,m 0 0 l 20 0 l 20 40 l 0 40)}`)
	require.NoError(t, err)
	require.NoError(t, c.Scale(2))
	assert.Equal(t, 2, c.Drawing.Scale)
	assert.Equal(t, SSARectangle{X1: 0, Y1: 0, X2: 20, Y2: 40}, c.Bounds())
	assert.Equal(t, `\clip(2,m 0 0 l 40 0 l 40 80 l 0 80)`, c.String())

	// A non-positive factor is rejected
	assert.Error(t, c.Scale(0))
	assert.Error(t, c.Scale(-1))
}

func TestSSAClipRoundTrip(t *testing.T) {
	for _, block := range []string{
		`{\clip(0,0,10,20)}`,
		`{\iclip(0,0,10,20)}`,
		`{\an8\clip(1,m 50 0 b 100 0 100 100 50 100 b 0 100 0 0 50 0)}`,
		`{\pos(400,570)\iclip(2,m 0 0 l 20 0 l 20 40 l 0 40)}`,
	} {
		t.Run(block, func(t *testing.T) {
			c, err := ParseSSAClip(block)
			require.NoError(t, err)
			out, err := ReplaceSSAClipInBlock(block, c)
			require.NoError(t, err)
			assert.Equal(t, block, out)
		})
	}
}

func TestReplaceSSAClipInBlock(t *testing.T) {
	// Unrelated tags and comments are preserved
	c, err := ParseSSAClip(`{\an8\iclip(0,0,10,20)}`)
	require.NoError(t, err)
	c.Translate(3, -2)
	out, err := ReplaceSSAClipInBlock(`{\an8\iclip(0,0,10,20)\b1 this is a comment}`, c)
	require.NoError(t, err)
	assert.Equal(t, `{\an8\iclip(3,-2,13,18)\b1 this is a comment}`, out)

	// Every clip of a line is replaced, text outside blocks is untouched
	out, err = ReplaceSSAClipInText(`Hello {\clip(0,0,1,1)}world{\i1}!`, c)
	require.NoError(t, err)
	assert.Equal(t, `Hello {\iclip(3,-2,13,18)}world{\i1}!`, out)

	// Missing clips are reported
	_, err = ReplaceSSAClipInBlock(`{\an8}`, c)
	assert.Error(t, err)
	_, err = ReplaceSSAClipInText(`Hello world`, c)
	assert.Error(t, err)
	_, err = ReplaceSSAClipInBlock(`{\clip(0,0,1,1)}`, nil)
	assert.Error(t, err)
}

func TestParseSSAClipErrors(t *testing.T) {
	for _, block := range []string{
		`{\an8}`,                   // no clip
		`{\clip(0,0,10)}`,          // not enough rectangle coordinates
		`{\clip(a,0,10,20)}`,       // invalid coordinate
		`{\clip(0,0,-1,-2)}`,       // inverted rectangle
		`{\clip(m)}`,               // move without coordinates
		`{\clip(l 0 0 l 1 1)}`,     // drawing does not start with m
		`{\clip(m 0 0 s 1 2 3 4)}`, // unsupported spline command
		`{\clip(m 0 0 b 1 2 3)}`,   // bezier with missing coordinates
		`{\clip(0,m 0 0 l 1 1)}`,   // non-positive scale
		`{\clip(}`,                 // empty drawing
	} {
		t.Run(block, func(t *testing.T) {
			_, err := ParseSSAClip(block)
			assert.Error(t, err)
		})
	}
}

func TestLineItemSSAClip(t *testing.T) {
	var li = LineItem{
		InlineStyle: &StyleAttributes{SSAEffect: `{\an8\iclip(0,0,10,20)}`},
		Text:        "glowing text",
	}
	c, err := li.SSAClip()
	require.NoError(t, err)
	require.NotNil(t, c)
	assert.True(t, c.Inverse)

	c.Translate(3, -2)
	require.NoError(t, li.SetSSAClip(c))
	assert.Equal(t, `{\an8\iclip(3,-2,13,18)}`, li.InlineStyle.SSAEffect)

	// Items without an override block have no clip and cannot be updated
	var plain = LineItem{Text: "hello"}
	c, err = plain.SSAClip()
	require.NoError(t, err)
	assert.Nil(t, c)
	assert.Error(t, plain.SetSSAClip(&SSAClip{Rectangle: &SSARectangle{X2: 1, Y2: 1}}))
}

func TestParseSSAClipNonFiniteCoordinates(t *testing.T) {
	// NaN and the infinities are not legal ASS coordinates
	for _, block := range []string{
		`{\clip(NaN,0,10,20)}`,
		`{\clip(0,0,+Inf,20)}`,
		`{\clip(m 0 0 l NaN 1)}`,
	} {
		t.Run(block, func(t *testing.T) {
			_, err := ParseSSAClip(block)
			assert.Error(t, err)
		})
	}

	// Fractional rectangle and drawing coordinates are accepted and preserved
	c, err := ParseSSAClip(`{\clip(0.5,1.25,10.75,20)}`)
	require.NoError(t, err)
	assert.Equal(t, `\clip(0.5,1.25,10.75,20)`, c.String())
}

func TestSSAClipZeroValue(t *testing.T) {
	// A hand-built clip with neither a rectangle nor a drawing must not panic
	var c SSAClip
	assert.Equal(t, SSARectangle{}, c.Bounds())
	c.Translate(3, -2)
	assert.NoError(t, c.Scale(2))
	assert.False(t, c.Inverse)
	assert.Equal(t, `\clip()`, c.String())
}

func TestSSAClipMultipleContours(t *testing.T) {
	// A second move implicitly closes the previous contour; both contours are
	// parsed, transformed and written back in order.
	c, err := ParseSSAClip(`{\clip(m 0 0 l 10 0 l 10 10 m 20 20 l 30 20 l 30 30)}`)
	require.NoError(t, err)
	assert.Equal(t, SSARectangle{X1: 0, Y1: 0, X2: 30, Y2: 30}, c.Bounds())
	c.Translate(1, 1)
	assert.Equal(t, `\clip(m 1 1 l 11 1 l 11 11 m 21 21 l 31 21 l 31 31)`, c.String())
}
