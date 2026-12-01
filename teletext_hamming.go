package astisub

import "math/bits"

// Hamming 24/18 coding as defined in ETS 300 706 subclause 8.3.
//
// A codeword spans three bytes, transmitted least significant bit first.
// Bit positions 1, 2, 4, 8, 16 and 24 are protection bits (P1-P6), the
// remaining 18 positions carry data bits D1-D18. Single bit errors can be
// corrected, double bit errors can be detected but not corrected.

// teletextHamming2418 parity-check masks, indexed by parity test A-F.
// Each mask covers the 24 codeword bits (bit 0 = transmitted position 1)
// involved in the corresponding odd parity test.
var teletextHamming2418ParityMasks = [6]uint32{
	// A: P1, D1, D2, D4, D5, D7, D9, D11, D12, D14, D16, D18
	0x555555,
	// B: P2, D1, D3, D4, D6, D7, D10, D11, D13, D14, D17, D18
	0x666666,
	// C: P3, D2, D3, D4, D8, D9, D10, D11, D15, D16, D17, D18
	0x787878,
	// D: P4, D5, D6, D7, D8, D9, D10, D11
	0x7f80,
	// E: P5, D12, D13, D14, D15, D16, D17, D18
	0x7f8000,
	// F: overall odd parity of all 24 bits
	0xffffff,
}

// teletextHamming2418Encode encodes an 18-bit data word into the three bytes
// of a Hamming 24/18 protected triplet, in transmission order (least
// significant bit first).
func teletextHamming2418Encode(data uint32) [3]byte {
	// Place data bits D1-D18 at codeword positions 3, 5, 6, 7, 9-15, 17-23,
	// i.e. every position that is not a protection bit.
	var cw uint32
	var dBit uint
	for pos := uint(1); pos <= 24; pos++ {
		if teletextHamming2418IsProtectionBit(pos) {
			continue
		}
		if data&(1<<dBit) != 0 {
			cw |= 1 << (pos - 1)
		}
		dBit++
	}

	// Compute protection bits with odd parity: each parity test must fail
	// (odd number of ones) on a valid codeword.
	protectionPositions := [6]uint{1, 2, 4, 8, 16, 24}
	for test, pos := range protectionPositions {
		mask := teletextHamming2418ParityMasks[test] &^ (1 << (pos - 1))
		if bits.OnesCount32(cw&mask)%2 == 0 {
			cw |= 1 << (pos - 1)
		}
	}

	return [3]byte{byte(cw), byte(cw >> 8), byte(cw >> 16)}
}

// teletextHamming2418Decode decodes a Hamming 24/18 protected triplet.
//
// It returns the 18 data bits, D1 as the least significant bit. A single bit
// error is corrected. ok is false when a double (or otherwise uncorrectable)
// error is detected; in that case the returned data must not be trusted.
func teletextHamming2418Decode(b [3]byte) (data uint32, ok bool) {
	cw := uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16

	// Syndrome built per ETS 300 706 subclause 8.3 note: a bit is set when
	// the corresponding odd parity test PASSES (the masked group contains an
	// odd number of ones).
	var syndrome uint
	for test := uint(0); test < 6; test++ {
		if bits.OnesCount32(cw&teletextHamming2418ParityMasks[test])%2 != 0 {
			syndrome |= 1 << test
		}
	}

	switch {
	case syndrome == 0x3f:
		// All six tests pass: no error.
	case syndrome == 0x1f:
		// Only the overall parity test fails: P6 (position 24) itself is
		// wrong, the 18 data bits are untouched.
	case syndrome < 0x20:
		// The overall parity test fails together with some of tests A-E: a
		// single bit is wrong. The syndrome locates it; the bit index is
		// 30 minus the syndrome (syndrome 8 -> position 23, syndrome 30 ->
		// position 1).
		cw ^= 1 << (0x1e - syndrome)
	default:
		// Tests A-E fail while the overall parity test passes: an even number
		// of bits is wrong, which cannot be corrected.
		return 0, false
	}

	// Extract data bits D1-D18 by dropping the protection bit positions.
	var dBit uint
	for pos := uint(1); pos <= 24; pos++ {
		if teletextHamming2418IsProtectionBit(pos) {
			continue
		}
		if cw&(1<<(pos-1)) != 0 {
			data |= 1 << dBit
		}
		dBit++
	}
	return data, true
}

// teletextHamming2418IsProtectionBit reports whether a 1-indexed codeword
// position carries a protection bit (positions 1, 2, 4, 8, 16 and 24).
func teletextHamming2418IsProtectionBit(pos uint) bool {
	switch pos {
	case 1, 2, 4, 8, 16, 24:
		return true
	}
	return false
}
