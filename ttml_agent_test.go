package astisub_test

import (
	"bytes"
	"io/ioutil"
	"strings"
	"testing"
	"time"

	"github.com/asticode/go-astisub"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ttmlAgentFixture is the fixed XML used by the agent tests: two voice roles
// declared in the head, and a single cue that switches speaker mid-sentence.
const ttmlAgentFixture = `<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:tts="http://www.w3.org/ns/ttml#styling" xmlns:ttm="http://www.w3.org/ns/ttml#metadata">
    <head>
        <metadata>
            <ttm:agent xml:id="alice" type="character">
                <ttm:name type="full">Alice</ttm:name>
            </ttm:agent>
            <ttm:agent xml:id="bob" type="person">
                <ttm:name type="full">Bob</ttm:name>
            </ttm:agent>
        </metadata>
    </head>
    <body>
        <div>
            <p begin="00:00:01.000" end="00:00:03.000" ttm:agent="alice">
                <span>Hello there. </span>
                <span ttm:agent="bob">Hi Alice.</span>
                <span> How are you?</span>
            </p>
        </div>
    </body>
</tt>`

// TestTTMLAgentsImport ensures the head agent definitions and the per-cue and
// per-span agent references are decoded, including a mid-cue speaker switch.
func TestTTMLAgentsImport(t *testing.T) {
	s, err := astisub.ReadFromTTML(strings.NewReader(ttmlAgentFixture))
	require.NoError(t, err)

	// Agents are keyed by ID and keep their type and names.
	require.Len(t, s.Agents, 2)
	require.Contains(t, s.Agents, "alice")
	assert.Equal(t, &astisub.TTMLAgent{
		ID:    "alice",
		Type:  astisub.TTMLAgentTypeCharacter,
		Names: []astisub.TTMLAgentName{{Type: astisub.TTMLAgentNameTypeFull, Value: "Alice"}},
	}, s.Agents["alice"])
	assert.Equal(t, &astisub.TTMLAgent{
		ID:    "bob",
		Type:  astisub.TTMLAgentTypePerson,
		Names: []astisub.TTMLAgentName{{Type: astisub.TTMLAgentNameTypeFull, Value: "Bob"}},
	}, s.Agents["bob"])

	// The cue keeps its own agent and its timing.
	require.Len(t, s.Items, 1)
	assert.Equal(t, s.Agents["alice"], s.Items[0].Agent)
	assert.Equal(t, time.Second, s.Items[0].StartAt)
	assert.Equal(t, 3*time.Second, s.Items[0].EndAt)

	// Text order and span ownership are preserved across the speaker switch.
	require.Len(t, s.Items[0].Lines, 1)
	items := s.Items[0].Lines[0].Items
	require.Len(t, items, 3)
	assert.Equal(t, "Hello there. ", items[0].Text)
	assert.Nil(t, items[0].Agent) // inherits the cue's agent
	assert.Equal(t, "Hi Alice.", items[1].Text)
	assert.Equal(t, s.Agents["bob"], items[1].Agent)
	assert.Equal(t, " How are you?", items[2].Text)
	assert.Nil(t, items[2].Agent)
	assert.Equal(t, "Hello there. Hi Alice. How are you?", s.Items[0].Lines[0].String())
}

// TestTTMLAgentsRoundTrip writes the parsed document back, checks the output is
// stable and re-reading it yields the same agents, references, timings and
// styles.
func TestTTMLAgentsRoundTrip(t *testing.T) {
	s, err := astisub.ReadFromTTML(strings.NewReader(ttmlAgentFixture))
	require.NoError(t, err)

	w := &bytes.Buffer{}
	require.NoError(t, s.WriteToTTML(w))

	// The two head definitions and both references are written.
	out := w.String()
	assert.Contains(t, out, `<ttm:agent xml:id="alice" type="character">`)
	assert.Contains(t, out, `<ttm:agent xml:id="bob" type="person">`)
	assert.Contains(t, out, `ttm:agent="alice"`)
	assert.Contains(t, out, `ttm:agent="bob"`)

	// Re-read and compare the role information.
	r, err := astisub.ReadFromTTML(bytes.NewReader(w.Bytes()))
	require.NoError(t, err)
	assert.Equal(t, s.Agents, r.Agents)
	require.Len(t, r.Items, 1)
	assert.Equal(t, r.Agents["alice"], r.Items[0].Agent)
	items := r.Items[0].Lines[0].Items
	require.Len(t, items, 3)
	assert.Equal(t, "Hello there. ", items[0].Text)
	assert.Equal(t, r.Agents["bob"], items[1].Agent)
	assert.Equal(t, " How are you?", items[2].Text)
	assert.Equal(t, s.Items[0].StartAt, r.Items[0].StartAt)
	assert.Equal(t, s.Items[0].EndAt, r.Items[0].EndAt)

	// Writing the re-read document again produces the same bytes.
	w2 := &bytes.Buffer{}
	require.NoError(t, r.WriteToTTML(w2))
	assert.Equal(t, out, w2.String())
}

// TestTTMLAgentsStylesRoundTrip makes sure agent metadata does not disturb the
// existing style round-trip.
func TestTTMLAgentsStylesRoundTrip(t *testing.T) {
	s, err := astisub.OpenFile("./testdata/example-in-agent.ttml")
	require.NoError(t, err)
	require.Len(t, s.Agents, 2)
	require.Contains(t, s.Styles, "whisper")

	items := s.Items[0].Lines[0].Items
	require.Len(t, items, 3)
	// Spans without their own agent inherit the cue's, so only the explicit
	// mid-cue speaker switch is recorded at span level.
	assert.Nil(t, items[0].Agent)
	require.NotNil(t, s.Items[0].Agent)
	assert.Equal(t, "alice", s.Items[0].Agent.ID)
	require.NotNil(t, items[1].Agent)
	assert.Equal(t, "narrator", items[1].Agent.ID)
	assert.Equal(t, "whisper", items[1].Style.ID)
	assert.Nil(t, items[2].Agent)
	require.NotNil(t, s.Items[1].Agent)
	assert.Equal(t, "narrator", s.Items[1].Agent.ID)

	w := &bytes.Buffer{}
	require.NoError(t, s.WriteToTTML(w))
	r, err := astisub.ReadFromTTML(bytes.NewReader(w.Bytes()))
	require.NoError(t, err)
	assert.Equal(t, s.Agents, r.Agents)
	assert.Equal(t, s.Styles["whisper"].ID, r.Styles["whisper"].ID)
	assert.Equal(t, s.Items[0].Lines[0].Items[1].Style.ID, r.Items[0].Lines[0].Items[1].Style.ID)
}

// TestTTMLAgentsNameAndActor exercises the full agent content model: several
// names (with distinct types) and an actor reference to another agent.
func TestTTMLAgentsNameAndActor(t *testing.T) {
	input := `<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata">
	<head><metadata>
		<ttm:agent xml:id="voice" type="person"><ttm:name type="full">Richard Burton</ttm:name></ttm:agent>
		<ttm:agent xml:id="alice" type="character">
			<ttm:name type="full">Alice Liddell</ttm:name>
			<ttm:name type="alias">Alice</ttm:name>
			<ttm:actor agent="voice"/>
		</ttm:agent>
	</metadata></head>
	<body><div><p begin="00:00:01.000" end="00:00:02.000" ttm:agent="alice">Hi</p></div></body>
</tt>`
	s, err := astisub.ReadFromTTML(strings.NewReader(input))
	require.NoError(t, err)
	require.Contains(t, s.Agents, "alice")
	assert.Equal(t, &astisub.TTMLAgent{
		ID:   "alice",
		Type: astisub.TTMLAgentTypeCharacter,
		Names: []astisub.TTMLAgentName{
			{Type: astisub.TTMLAgentNameTypeFull, Value: "Alice Liddell"},
			{Type: astisub.TTMLAgentNameTypeAlias, Value: "Alice"},
		},
		Actor: s.Agents["voice"],
	}, s.Agents["alice"])

	w := &bytes.Buffer{}
	require.NoError(t, s.WriteToTTML(w))
	assert.Contains(t, w.String(), `<ttm:name type="full">Alice Liddell</ttm:name>`)
	assert.Contains(t, w.String(), `<ttm:name type="alias">Alice</ttm:name>`)
	assert.Contains(t, w.String(), `<ttm:actor agent="voice">`)

	r, err := astisub.ReadFromTTML(bytes.NewReader(w.Bytes()))
	require.NoError(t, err)
	assert.Equal(t, s.Agents, r.Agents)
}

// TestTTMLAgentsInherited checks that agent attributes on the body and div
// cascade down to the cues like region and style do.
func TestTTMLAgentsInherited(t *testing.T) {
	input := `<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata">
	<head><metadata>
		<ttm:agent xml:id="body" type="person"><ttm:name type="full">Body</ttm:name></ttm:agent>
		<ttm:agent xml:id="div" type="person"><ttm:name type="full">Div</ttm:name></ttm:agent>
		<ttm:agent xml:id="cue" type="person"><ttm:name type="full">Cue</ttm:name></ttm:agent>
	</metadata></head>
	<body ttm:agent="body">
		<div ttm:agent="div">
			<p begin="1s" end="2s"><span>first</span></p>
			<p begin="3s" end="4s" ttm:agent="cue"><span>second</span></p>
		</div>
	</body>
</tt>`
	s, err := astisub.ReadFromTTML(strings.NewReader(input))
	require.NoError(t, err)
	require.Len(t, s.Items, 2)
	require.NotNil(t, s.Items[0].Agent)
	assert.Equal(t, "div", s.Items[0].Agent.ID)
	require.NotNil(t, s.Items[1].Agent)
	assert.Equal(t, "cue", s.Items[1].Agent.ID)
}

// TestTTMLAgentsErrors checks duplicate IDs, dangling references and invalid
// agent definitions are reported explicitly.
func TestTTMLAgentsErrors(t *testing.T) {
	head := func(agents string) string {
		return `<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata"><head><metadata>` +
			agents +
			`</metadata></head><body><div><p begin="1s" end="2s">x</p></div></body></tt>`
	}

	for _, tc := range []struct {
		name string
		in   string
	}{
		{
			name: "duplicate id",
			in: head(`<ttm:agent xml:id="a" type="person"><ttm:name type="full">A</ttm:name></ttm:agent>` +
				`<ttm:agent xml:id="a" type="person"><ttm:name type="full">B</ttm:name></ttm:agent>`),
		},
		{
			name: "missing id",
			in:   head(`<ttm:agent type="person"><ttm:name type="full">A</ttm:name></ttm:agent>`),
		},
		{
			name: "missing type",
			in:   head(`<ttm:agent xml:id="a"><ttm:name type="full">A</ttm:name></ttm:agent>`),
		},
		{
			name: "invalid type",
			in:   head(`<ttm:agent xml:id="a" type="robot"><ttm:name type="full">A</ttm:name></ttm:agent>`),
		},
		{
			name: "invalid name type",
			in:   head(`<ttm:agent xml:id="a" type="person"><ttm:name type="nickname">A</ttm:name></ttm:agent>`),
		},
		{
			name: "empty name",
			in:   head(`<ttm:agent xml:id="a" type="person"><ttm:name type="full">  </ttm:name></ttm:agent>`),
		},
		{
			name: "actor missing agent",
			in:   head(`<ttm:agent xml:id="a" type="character"><ttm:name type="full">A</ttm:name><ttm:actor/></ttm:agent>`),
		},
		{
			name: "actor dangling",
			in:   head(`<ttm:agent xml:id="a" type="character"><ttm:name type="full">A</ttm:name><ttm:actor agent="nope"/></ttm:agent>`),
		},
		{
			name: "actor self reference",
			in:   head(`<ttm:agent xml:id="a" type="character"><ttm:name type="full">A</ttm:name><ttm:actor agent="a"/></ttm:agent>`),
		},
		{
			name: "dangling cue reference",
			in: `<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata">` +
				`<head><metadata><ttm:agent xml:id="a" type="person"><ttm:name type="full">A</ttm:name></ttm:agent></metadata></head>` +
				`<body><div><p begin="1s" end="2s" ttm:agent="missing">x</p></div></body></tt>`,
		},
		{
			name: "dangling span reference",
			in: `<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata"><head><metadata></metadata></head>` +
				`<body><div><p begin="1s" end="2s"><span ttm:agent="missing">x</span></p></div></body></tt>`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := astisub.ReadFromTTML(strings.NewReader(tc.in))
			assert.Error(t, err)
		})
	}
}

// TestTTMLAgentsAbsent ensures a document without agents behaves exactly as
// before: no agents, no agent fields and byte-identical output.
func TestTTMLAgentsAbsent(t *testing.T) {
	s, err := astisub.OpenFile("./testdata/example-in.ttml")
	require.NoError(t, err)
	assert.Empty(t, s.Agents)
	for _, item := range s.Items {
		assert.Nil(t, item.Agent)
		for _, line := range item.Lines {
			for _, li := range line.Items {
				assert.Nil(t, li.Agent)
			}
		}
	}

	w := &bytes.Buffer{}
	require.NoError(t, s.WriteToTTML(w))
	golden, err := ioutil.ReadFile("./testdata/example-out.ttml")
	require.NoError(t, err)
	assert.Equal(t, string(golden), w.String())
	assert.NotContains(t, w.String(), "ttm:agent")
}

// TestTTMLAgentsReferenceWhitespace makes sure the IDREFS whitespace is
// tolerated while a reference designating several agents is rejected.
func TestTTMLAgentsReferenceWhitespace(t *testing.T) {
	agents := `<ttm:agent xml:id="a" type="person"><ttm:name type="full">A</ttm:name></ttm:agent>`
	s, err := astisub.ReadFromTTML(strings.NewReader(
		`<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata"><head><metadata>` + agents +
			`</metadata></head><body><div><p begin="1s" end="2s" ttm:agent=" a ">x</p></div></body></tt>`))
	require.NoError(t, err)
	require.NotNil(t, s.Items[0].Agent)
	assert.Equal(t, "a", s.Items[0].Agent.ID)

	_, err = astisub.ReadFromTTML(strings.NewReader(
		`<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata"><head><metadata>` + agents +
			`<ttm:agent xml:id="b" type="person"><ttm:name type="full">B</ttm:name></ttm:agent>` +
			`</metadata></head><body><div><p begin="1s" end="2s" ttm:agent="a b">x</p></div></body></tt>`))
	assert.Error(t, err)
}

// TestTTMLAgentsNameWithoutType makes sure a name without a type is tolerated
// since it is a common shorthand.
func TestTTMLAgentsNameWithoutType(t *testing.T) {
	s, err := astisub.ReadFromTTML(strings.NewReader(
		`<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata"><head><metadata>` +
			`<ttm:agent xml:id="a" type="person"><ttm:name>Plain</ttm:name></ttm:agent>` +
			`</metadata></head><body><div><p begin="1s" end="2s">x</p></div></body></tt>`))
	require.NoError(t, err)
	assert.Equal(t, []astisub.TTMLAgentName{{Value: "Plain"}}, s.Agents["a"].Names)
}

// TestTTMLAgentsMerge makes sure merging subtitles also merges their agents.
func TestTTMLAgentsMerge(t *testing.T) {
	s1, err := astisub.ReadFromTTML(strings.NewReader(ttmlAgentFixture))
	require.NoError(t, err)
	s2, err := astisub.ReadFromTTML(strings.NewReader(strings.NewReplacer(
		`xml:id="bob"`, `xml:id="carol"`,
		`ttm:agent="bob"`, `ttm:agent="carol"`,
	).Replace(ttmlAgentFixture)))
	require.NoError(t, err)

	s1.Merge(s2)
	assert.Contains(t, s1.Agents, "alice")
	assert.Contains(t, s1.Agents, "bob")
	assert.Contains(t, s1.Agents, "carol")
}
