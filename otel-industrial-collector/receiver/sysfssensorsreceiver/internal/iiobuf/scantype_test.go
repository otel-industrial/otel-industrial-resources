package iiobuf

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseScanType(t *testing.T) {
	tests := []struct {
		in   string
		want ScanType
	}{
		{"le:s16/16>>0", ScanType{Signed: true, Bits: 16, StorageBits: 16, Repeat: 1}},
		{"le:s16/16>>0\n", ScanType{Signed: true, Bits: 16, StorageBits: 16, Repeat: 1}},
		{"be:u12/16>>4", ScanType{BigEndian: true, Bits: 12, StorageBits: 16, Repeat: 1, Shift: 4}},
		{"le:s64/64>>0", ScanType{Signed: true, Bits: 64, StorageBits: 64, Repeat: 1}},
		{"le:u8/8", ScanType{Bits: 8, StorageBits: 8, Repeat: 1}},
		{"be:s24/32>>8", ScanType{BigEndian: true, Signed: true, Bits: 24, StorageBits: 32, Repeat: 1, Shift: 8}},
		{"le:s16/16X3>>0", ScanType{Signed: true, Bits: 16, StorageBits: 16, Repeat: 3}},
		{"be:u32/32X4", ScanType{BigEndian: true, Bits: 32, StorageBits: 32, Repeat: 4}},
		{"le:u16/16X1>>2", ScanType{Bits: 16, StorageBits: 16, Repeat: 1, Shift: 2}},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			got, err := ParseScanType(tc.in)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestParseScanTypeMalformed(t *testing.T) {
	for _, in := range []string{
		"",
		"\n",
		"le",
		"le:",
		"xx:s16/16>>0",
		"LE:s16/16>>0",
		"le:f16/16>>0",
		"le s16/16>>0",
		"le:s/16>>0",
		"le:s16/>>0",
		"le:s16",
		"le:s16/16>>",
		"le:s16/16>0",
		"le:s16/16>>x",
		"le:s16/16>>-1",
		"le:s-16/16",
		"le:s+16/16",
		"le:s16/16X",
		"le:s16/16X0",
		"le:s16/16Xa",
		"le:s16/16X2000",
		"le:s16/16>>0>>0",
		"le:s16/16>>0 junk",
		"le:s0/16",
		"le:s17/16",
		"le:s16/12",
		"le:s16/0",
		"le:s16/128",
		"le:s16/16>>16",
		"le:s16/16>>99999999999999999999",
		"le:s99999999999999999999/16",
	} {
		t.Run(in, func(t *testing.T) {
			_, err := ParseScanType(in)
			require.Error(t, err)
		})
	}
}

func FuzzParseScanType(f *testing.F) {
	for _, s := range []string{
		"le:s16/16>>0", "be:u12/16>>4", "le:s16/16X3>>0", "", "le:", "le:s16/16X>>", "be:u64/64",
		"le:s999999999999999999999/16", "le:s16/16>>-1",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		st, err := ParseScanType(s)
		if err != nil {
			return
		}
		// Anything accepted must be a usable type.
		_, err = NewLayout([]ScanElement{{Key: "k", Type: st}})
		require.NoError(t, err)
	})
}
