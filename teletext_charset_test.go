package astisub

import (
	"math/bits"
	"testing"
	"time"

	"github.com/asticode/go-astikit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hamming84CleanCode maps a 4-bit nibble to a Hamming 8/4 protected byte that
// astikit.ByteHamming84Decode decodes back to that exact nibble with all four
// parity tests passing (no bit error). The entries are the clean codewords
// derived from astikit's own decode table, matching the byte layout used by
// the production packet-header/designation parsing.
var hamming84CleanCode = [16]uint8{
	0x00: 0xe8,
	0x01: 0x00,
	0x02: 0xd2,
	0x03: 0x3a,
	0x04: 0x66,
	0x05: 0x8e,
	0x06: 0x5c,
	0x07: 0xb4,
	0x08: 0x4b,
	0x09: 0xa3,
	0x0a: 0x71,
	0x0b: 0x99,
	0x0c: 0xc5,
	0x0d: 0x2d,
	0x0e: 0xff,
	0x0f: 0x17,
}

func hamming84Encode(d uint8) uint8 {
	return hamming84CleanCode[d&0xf]
}

// buildPacketHeader builds the payload (after the prefix) of a packet X/0.
// charsetCode is the C12-C14 national option subset code.
func buildPacketHeader(pageNumberTens, pageNumberUnits, charsetCode uint8) []byte {
	return []byte{
		hamming84Encode(pageNumberUnits),  // i[0] page number units
		hamming84Encode(pageNumberTens),   // i[1] page number tens
		hamming84Encode(0),                // i[2] S1
		hamming84Encode(0),                // i[3] S2
		hamming84Encode(0),                // i[4] S3
		hamming84Encode(0),                // i[5] C5-C8 (no subtitle flag)
		hamming84Encode(0),                // i[6] C9-C11
		hamming84Encode(charsetCode << 1), // i[7] C11=0, C12-C14 = charset code
	}
}

// buildPacket28Or29 builds the payload (after the prefix) of a packet X/28 or
// M/29: a Hamming 8/4 designation code followed by 13 Hamming 24/18 triplets.
// Only the first triplet carries a meaningful value here.
func buildPacket28Or29(designationCode uint8, triplet1 uint32) []byte {
	out := []byte{hamming84Encode(designationCode)}
	first := teletextHamming2418Encode(triplet1 & 0x3ffff)
	out = append(out, first[:]...)
	// The remaining 12 triplets are valid encodings of zero.
	for n := 0; n < 12; n++ {
		z := teletextHamming2418Encode(0)
		out = append(out, z[:]...)
	}
	return out
}

// buildDisplayRow builds the 40-byte on-the-wire payload of a display packet
// (X/1-X/25): a start-of-row code followed by a string, padded with spaces.
// The production parser reverses each byte and then strips its odd-parity bit
// (see parsePacketData), so a stored 7-bit value v is transmitted as the bit
// reversal of v plus an odd-parity bit in its MSB.
func buildDisplayRow(text string) []byte {
	wire := func(v byte) byte {
		// bit 8 is the parity bit, set so the byte (MSB-first) contains an
		// odd number of ones (ETS 300 706 subclause 8.1).
		if bits.OnesCount8(v)%2 == 0 {
			v |= 0x80
		}
		return bits.Reverse8(v)
	}
	row := make([]byte, 40)
	row[0] = wire(0xb) // start-of-row
	for idx, c := range []byte(text) {
		if idx+1 < 40 {
			row[idx+1] = wire(c)
		}
	}
	for idx := len(text) + 1; idx < 40; idx++ {
		row[idx] = wire(' ')
	}
	return row
}

// charsetTriplet builds an 18-bit X/28/M/29 Format 1 triplet 1 value from a
// 7-bit character set designation (bits 8-14): the low 4 page-function bits
// are zero for a basic Level 1 page (X/28) / the 7-bit function is zero for
// M/29, so both packet kinds share the same encoding here.
func charsetTriplet(charsetDesignation uint8) uint32 {
	return uint32(charsetDesignation) << 7
}

func newTestBuffer() *teletextPageBuffer {
	cd := newTeletextCharacterDecoder()
	// Fixed target page: magazine 1, page 0x23 = 35.
	return newTeletextPageBuffer(135, cd)
}

func feedHeader(b *teletextPageBuffer, t time.Time) {
	b.parsePacket(buildPacketHeader(3, 5, 0), 1, 0, t)
}

// TestTeletextCharsetM29FirstPacket makes sure a magazine-level M/29 packet
// initializes the character set even before any page is being received,
// without panicking on a nil state.
func TestTeletextCharsetM29FirstPacket(t *testing.T) {
	b := newTestBuffer()

	// M/29 with designation 0 and a German (Cyrillic option 1, designation 4)
	// character set, sent before the first page header.
	require.NotPanics(t, func() {
		b.parsePacket(buildPacket28Or29(0, charsetTriplet(4)), 1, 29, time.Unix(0, 0))
	})
	require.NotNil(t, b.cd.tripletM29)
	assert.Equal(t, charsetTriplet(4), *b.cd.tripletM29)

	// A page using national option code 0 now renders with the Cyrillic G0 set.
	feedHeader(b, time.Unix(1, 0))
	b.parsePacket(buildDisplayRow("A"), 1, 1, time.Unix(1, 0))
	pages := b.dump(time.Unix(2, 0))
	require.Len(t, pages, 1)

	s := &Subtitles{}
	pages[0].parse(s, b.cd, time.Unix(0, 0))
	require.Len(t, s.Items, 1)
	// Cyrillic option 1 maps capital A (0x41) to U+0410 (Cyrillic A).
	assert.Equal(t, "А", s.Items[0].Lines[0].Items[0].Text)
}

// TestTeletextCharsetX28OverridesM29 verifies the page-related X/28
// designation takes precedence over the magazine-related M/29 designation,
// and that the next page without an X/28 falls back to M/29 again.
func TestTeletextCharsetX28OverridesM29(t *testing.T) {
	b := newTestBuffer()

	// Magazine default: designation 4 (Cyrillic option 1 family).
	b.parsePacket(buildPacket28Or29(0, charsetTriplet(4)), 1, 29, time.Unix(0, 0))

	// Page 1 carries its own X/28: designation 0 (Latin family).
	feedHeader(b, time.Unix(1, 0))
	b.parsePacket(buildPacket28Or29(0, charsetTriplet(0)), 1, 28, time.Unix(1, 0))
	require.NotNil(t, b.currentPage.tripletX28)
	b.parsePacket(buildDisplayRow("A"), 1, 1, time.Unix(1, 0))

	// End page 1 by starting page 2 (same magazine, no X/28 of its own).
	feedHeader(b, time.Unix(3, 0))
	require.Nil(t, b.currentPage.tripletX28)
	b.parsePacket(buildDisplayRow("A"), 1, 1, time.Unix(3, 0))

	// The second header moved page 1 to donePages; dump flushes page 2.
	pages := append(b.donePages, b.dump(time.Unix(4, 0))...)
	require.Len(t, pages, 2)

	s := &Subtitles{}
	for _, p := range pages {
		p.parse(s, b.cd, time.Unix(0, 0))
	}
	require.Len(t, s.Items, 2)
	// Page 1 used its own Latin designation: A stays Latin U+0041.
	assert.Equal(t, "A", s.Items[0].Lines[0].Items[0].Text)
	// Page 2 had no X/28 and falls back to the magazine M/29 Cyrillic set.
	assert.Equal(t, "А", s.Items[1].Lines[0].Items[0].Text)
}

// TestTeletextCharsetHammingSingleBitCorrection perturbs every bit of a valid
// X/28 triplet one at a time and checks the character set is still decoded
// correctly.
func TestTeletextCharsetHammingSingleBitCorrection(t *testing.T) {
	for pos := uint(0); pos < 24; pos++ {
		b := newTestBuffer()
		raw := buildPacket28Or29(0, charsetTriplet(4))
		// Corrupt one bit in the first triplet (bytes 1..3 of the payload).
		raw[1+pos/8] ^= 1 << (pos % 8)

		feedHeader(b, time.Unix(1, 0))
		b.parsePacket(raw, 1, 28, time.Unix(1, 0))
		require.NotNil(t, b.currentPage.tripletX28, "position %d rejected", pos+1)
		assert.Equal(t, charsetTriplet(4), *b.currentPage.tripletX28,
			"single bit error at position %d not corrected", pos+1)
	}
}

// TestTeletextCharsetHammingDoubleBitRejection perturbs two bits and checks
// the bad triplet is rejected rather than overwriting a previously valid
// character set.
func TestTeletextCharsetHammingDoubleBitRejection(t *testing.T) {
	for p1 := uint(0); p1 < 24; p1++ {
		for p2 := p1 + 1; p2 < 24; p2++ {
			b := newTestBuffer()
			// Establish a valid magazine-level designation first.
			b.parsePacket(buildPacket28Or29(0, charsetTriplet(4)), 1, 29, time.Unix(0, 0))

			feedHeader(b, time.Unix(1, 0))

			// A doubly-corrupted X/28 must be ignored.
			raw := buildPacket28Or29(0, charsetTriplet(0))
			raw[1+p1/8] ^= 1 << (p1 % 8)
			raw[1+p2/8] ^= 1 << (p2 % 8)
			b.parsePacket(raw, 1, 28, time.Unix(1, 0))
			assert.Nil(t, b.currentPage.tripletX28,
				"double bit error at positions %d/%d not rejected", p1+1, p2+1)

			// The page must still decode using the untouched M/29 set, no panic.
			b.parsePacket(buildDisplayRow("A"), 1, 1, time.Unix(1, 0))
			pages := b.dump(time.Unix(2, 0))
			require.Len(t, pages, 1)
			s := &Subtitles{}
			pages[0].parse(s, b.cd, time.Unix(0, 0))
			require.Len(t, s.Items, 1)
			assert.Equal(t, "А", s.Items[0].Lines[0].Items[0].Text)
		}
	}
}

// TestTeletextCharsetBadPacketThenRecovery sends an uncorrectable packet and
// verifies a following, clean page still decodes with the correct character
// set, end to end, without panicking.
func TestTeletextCharsetBadPacketThenRecovery(t *testing.T) {
	b := newTestBuffer()

	// First page: a corrupted X/28 triplet that cannot be decoded.
	feedHeader(b, time.Unix(1, 0))
	bad := buildPacket28Or29(0, charsetTriplet(0))
	bad[1] ^= 0xff
	bad[2] ^= 0x0f
	b.parsePacket(bad, 1, 28, time.Unix(1, 0))
	assert.Nil(t, b.currentPage.tripletX28)
	b.parsePacket(buildDisplayRow("A"), 1, 1, time.Unix(1, 0))

	// Second page: a clean, valid X/28 (German national subset, designation 0
	// code 4) must be accepted and applied.
	feedHeader(b, time.Unix(3, 0))
	b.parsePacket(buildPacket28Or29(0, charsetTriplet(0)), 1, 28, time.Unix(3, 0))
	require.NotNil(t, b.currentPage.tripletX28)
	b.parsePacket(buildDisplayRow("A"), 1, 1, time.Unix(3, 0))

	pages := append(b.donePages, b.dump(time.Unix(4, 0))...)
	require.Len(t, pages, 2)

	s := &Subtitles{}
	for _, p := range pages {
		p.parse(s, b.cd, time.Unix(0, 0))
	}
	require.Len(t, s.Items, 2)
	// Default Latin G0 (no designation active) keeps A as Latin U+0041.
	assert.Equal(t, "A", s.Items[0].Lines[0].Items[0].Text)
	assert.Equal(t, "A", s.Items[1].Lines[0].Items[0].Text)
}

// TestTeletextCharsetFormatAndDesignationGuards checks that non-Format-1
// X/28 packets and unsupported designation codes are ignored.
func TestTeletextCharsetFormatAndDesignationGuards(t *testing.T) {
	b := newTestBuffer()
	feedHeader(b, time.Unix(1, 0))

	// X/28 with a non-zero page function is not Format 1 basic LOP.
	b.parsePacket(buildPacket28Or29(0, 0x1), 1, 28, time.Unix(1, 0))
	assert.Nil(t, b.currentPage.tripletX28)

	// Designation codes other than 0 and 4 use a different triplet layout.
	b.parsePacket(buildPacket28Or29(1, charsetTriplet(0)), 1, 28, time.Unix(1, 0))
	assert.Nil(t, b.currentPage.tripletX28)

	// M/29 with a non-zero packet function (bits 1-7) is reserved.
	b.parsePacket(buildPacket28Or29(0, 0x1), 1, 29, time.Unix(1, 0))
	assert.Nil(t, b.cd.tripletM29)

	// A valid Format 1 X/28 is still accepted afterwards.
	b.parsePacket(buildPacket28Or29(4, charsetTriplet(0)), 1, 28, time.Unix(1, 0))
	require.NotNil(t, b.currentPage.tripletX28)
	assert.Equal(t, charsetTriplet(0), *b.currentPage.tripletX28)
}

// TestTeletextCharsetTruncatedPacket guards against a too-short packet that
// previously could index out of bounds.
func TestTeletextCharsetTruncatedPacket(t *testing.T) {
	b := newTestBuffer()
	feedHeader(b, time.Unix(1, 0))
	assert.NotPanics(t, func() {
		b.parsePacket([]byte{hamming84Encode(0), 0x00, 0x00}, 1, 28, time.Unix(1, 0))
		b.parsePacket([]byte{hamming84Encode(0)}, 1, 29, time.Unix(1, 0))
		b.parsePacket([]byte{}, 1, 28, time.Unix(1, 0))
	})
	assert.Nil(t, b.currentPage.tripletX28)
	assert.Nil(t, b.cd.tripletM29)
}

// keep astikit import used even if helpers change.
var _ = astikit.UInt8Ptr
