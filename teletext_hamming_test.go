package astisub

import (
	"math/bits"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTeletextHamming2418EncodeDecode(t *testing.T) {
	// Every valid 18-bit data word must round-trip exactly.
	for data := uint32(0); data < 1<<18; data++ {
		b := teletextHamming2418Encode(data)
		got, ok := teletextHamming2418Decode(b)
		require.True(t, ok, "codeword for data %#x rejected: %#v", data, b)
		assert.Equal(t, data, got)
	}
}

func TestTeletextHamming2418SingleBitErrors(t *testing.T) {
	// Every single bit flip of every valid codeword must be corrected back to
	// the original data, including flips of the protection bits.
	for data := uint32(0); data < 1<<18; data += 997 {
		b := teletextHamming2418Encode(data)
		cw := uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16
		for pos := uint(0); pos < 24; pos++ {
			wrong := cw ^ (1 << pos)
			got, ok := teletextHamming2418Decode([3]byte{byte(wrong), byte(wrong >> 8), byte(wrong >> 16)})
			require.True(t, ok, "single bit error at position %d not corrected", pos+1)
			assert.Equal(t, data, got, "wrong correction for bit position %d", pos+1)
		}
	}
}

func TestTeletextHamming2418DoubleBitErrors(t *testing.T) {
	// Every double bit flip must be detected as uncorrectable: a decoder must
	// never silently return a corrected word.
	for data := uint32(0); data < 1<<18; data += 4999 {
		b := teletextHamming2418Encode(data)
		cw := uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16
		for p1 := uint(0); p1 < 24; p1++ {
			for p2 := p1 + 1; p2 < 24; p2++ {
				wrong := cw ^ (1 << p1) ^ (1 << p2)
				_, ok := teletextHamming2418Decode([3]byte{byte(wrong), byte(wrong >> 8), byte(wrong >> 16)})
				assert.False(t, ok, "double bit error at positions %d/%d not detected", p1+1, p2+1)
			}
		}
	}
}

func TestTeletextHamming2418ParityLayout(t *testing.T) {
	// A valid codeword passes every odd parity test from ETS 300 706 8.3,
	// which means each masked group contains an odd number of ones.
	b := teletextHamming2418Encode(0x2a1b3)
	cw := uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16
	for test, mask := range teletextHamming2418ParityMasks {
		assert.Equal(t, 1, bits.OnesCount32(cw&mask)%2, "parity test %d failed", test)
	}
}

// TestTeletextHamming2418SpecCodeword checks a hand-built codeword whose
// protection bits follow the ETS 300 706 8.3 encoding formulas.
func TestTeletextHamming2418SpecCodeword(t *testing.T) {
	// D1..D18 = 0b10_1101_0010_1110_0101 (MSB D18 ... LSB D1)
	var d [18]byte
	const dataBits = "101101001011100101"
	for idx, c := range dataBits {
		d[idx] = byte(c - '0')
	}

	// Build the 24 codeword bits, index 0 = transmitted position 1.
	var cw [24]byte
	dataIdx := 0
	for pos := 1; pos <= 24; pos++ {
		if teletextHamming2418IsProtectionBit(uint(pos)) {
			continue
		}
		cw[pos-1] = d[dataIdx]
		dataIdx++
	}
	// Encoding formulas copied verbatim from ETS 300 706 subclause 8.3
	// (positions are 1-indexed codeword bit positions).
	get := func(positions ...int) byte {
		var p byte
		for _, pst := range positions {
			p ^= cw[pst-1]
		}
		return p
	}
	not := func(b byte) byte { return b ^ 1 }
	cw[0] = not(get(3, 5, 7, 9, 11, 13, 15, 17, 19, 21, 23))  // P1
	cw[1] = not(get(3, 6, 7, 10, 11, 14, 15, 18, 19, 22, 23)) // P2
	cw[3] = not(get(5, 6, 7, 12, 13, 14, 15, 20, 21, 22, 23)) // P3
	cw[7] = not(get(9, 10, 11, 12, 13, 14, 15))               // P4
	cw[15] = not(get(17, 18, 19, 20, 21, 22, 23))             // P5
	cw[23] = not(get(1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14,
		15, 16, 17, 18, 19, 20, 21, 22, 23)) // P6: XOR of the other 23 bits

	var cwVal uint32
	for idx, v := range cw {
		cwVal |= uint32(v) << idx
	}
	raw := [3]byte{byte(cwVal), byte(cwVal >> 8), byte(cwVal >> 16)}

	// The encoder must produce the same codeword.
	var data uint32
	for idx, v := range d {
		data |= uint32(v) << idx
	}
	assert.Equal(t, raw, teletextHamming2418Encode(data))

	// And the decoder must recover the data with ok == true.
	got, ok := teletextHamming2418Decode(raw)
	require.True(t, ok)
	assert.Equal(t, data, got)
}
