package iiobuf

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func st(t *testing.T, s string) ScanType {
	t.Helper()
	v, err := ParseScanType(s)
	require.NoError(t, err)
	return v
}

func layout(t *testing.T, elems ...ScanElement) Layout {
	t.Helper()
	l, err := NewLayout(elems)
	require.NoError(t, err)
	return l
}

func TestLayoutAccelWithTimestamp(t *testing.T) {
	// Three 16-bit channels end at byte 6, so the 64-bit timestamp is padded
	// to byte 8 and the scan is 16 bytes (iio_compute_scan_bytes).
	l := layout(t,
		ScanElement{Key: "accel_x", Index: 0, Type: st(t, "le:s16/16>>0")},
		ScanElement{Key: "accel_y", Index: 1, Type: st(t, "le:s16/16>>0")},
		ScanElement{Key: "accel_z", Index: 2, Type: st(t, "le:s16/16>>0")},
		ScanElement{Key: "timestamp", Index: 3, Type: st(t, "le:s64/64>>0"), IsTimestamp: true},
	)
	require.Equal(t, 16, l.ScanBytes())

	scan := []byte{
		0x01, 0x00, // x = 1
		0xFF, 0xFF, // y = -1
		0x00, 0x80, // z = -32768
		0xAA, 0xAA, // padding, ignored
		0x10, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, // ts = 16
	}
	vals, ts, hasTS, err := l.Decode(scan)
	require.NoError(t, err)
	require.Equal(t, map[string]int64{"accel_x": 1, "accel_y": -1, "accel_z": -32768}, vals)
	require.Equal(t, int64(16), ts)
	require.True(t, hasTS)
}

func TestLayoutMixedWidths(t *testing.T) {
	// u16@0, s32@4 (aligned to 4), s64 timestamp@8; total 16.
	l := layout(t,
		ScanElement{Key: "a", Index: 0, Type: st(t, "le:u16/16>>0")},
		ScanElement{Key: "b", Index: 1, Type: st(t, "le:s32/32>>0")},
		ScanElement{Key: "timestamp", Index: 2, Type: st(t, "le:s64/64>>0"), IsTimestamp: true},
	)
	require.Equal(t, 16, l.ScanBytes())
	scan := []byte{
		0x34, 0x12, 0, 0,
		0xFE, 0xFF, 0xFF, 0xFF,
		0xE8, 0x03, 0, 0, 0, 0, 0, 0,
	}
	vals, ts, hasTS, err := l.Decode(scan)
	require.NoError(t, err)
	require.Equal(t, map[string]int64{"a": 0x1234, "b": -2}, vals)
	require.Equal(t, int64(1000), ts)
	require.True(t, hasTS)
}

func TestLayoutTrailingPaddingToLargest(t *testing.T) {
	// s64@0, u16@8 ends at 10; the scan is padded to 16 so the next scan's
	// 64-bit element stays aligned.
	l := layout(t,
		ScanElement{Key: "big", Index: 0, Type: st(t, "le:s64/64>>0")},
		ScanElement{Key: "small", Index: 1, Type: st(t, "le:u16/16>>0")},
	)
	require.Equal(t, 16, l.ScanBytes())
}

func TestLayoutSingleByteAndNoPadding(t *testing.T) {
	l := layout(t,
		ScanElement{Key: "a", Index: 0, Type: st(t, "le:u8/8>>0")},
		ScanElement{Key: "b", Index: 1, Type: st(t, "le:s8/8>>0")},
	)
	require.Equal(t, 2, l.ScanBytes())
	vals, _, hasTS, err := l.Decode([]byte{0xFF, 0xFF})
	require.NoError(t, err)
	require.Equal(t, map[string]int64{"a": 255, "b": -1}, vals)
	require.False(t, hasTS)
}

func TestLayoutOrdersByIndex(t *testing.T) {
	l := layout(t,
		ScanElement{Key: "timestamp", Index: 5, Type: st(t, "le:s64/64>>0"), IsTimestamp: true},
		ScanElement{Key: "b", Index: 2, Type: st(t, "le:u16/16>>0")},
		ScanElement{Key: "a", Index: 0, Type: st(t, "le:u16/16>>0")},
	)
	require.Equal(t, 16, l.ScanBytes())
	scan := make([]byte, 16)
	scan[0], scan[2], scan[8] = 1, 2, 3
	vals, ts, hasTS, err := l.Decode(scan)
	require.NoError(t, err)
	require.Equal(t, map[string]int64{"a": 1, "b": 2}, vals)
	require.Equal(t, int64(3), ts)
	require.True(t, hasTS)
}

func TestLayoutRepeat(t *testing.T) {
	// The kernel rounds repeat up to a power of two for the slot size, so
	// s16X3 takes 2*4 = 8 bytes and is aligned to 8. u8@0, then s16X3@8
	// (values at 8, 10, 12), total 16.
	l := layout(t,
		ScanElement{Key: "flag", Index: 0, Type: st(t, "le:u8/8>>0")},
		ScanElement{Key: "vec", Index: 1, Type: st(t, "le:s16/16X3>>0")},
	)
	require.Equal(t, 16, l.ScanBytes())
	scan := []byte{
		7, 0, 0, 0, 0, 0, 0, 0,
		0x01, 0x00, 0xFF, 0xFF, 0x03, 0x00, 0xEE, 0xEE,
	}
	vals, _, _, err := l.Decode(scan)
	require.NoError(t, err)
	require.Equal(t, map[string]int64{"flag": 7, "vec#0": 1, "vec#1": -1, "vec#2": 3}, vals)
}

func TestLayoutRepeatPowerOfTwoAndLargest(t *testing.T) {
	// s32X4 is exactly 16 bytes and is the largest, so the scan aligns to 16
	// even though the timestamp is only 8.
	l := layout(t,
		ScanElement{Key: "q", Index: 0, Type: st(t, "be:s32/32X4>>0")},
		ScanElement{Key: "timestamp", Index: 1, Type: st(t, "le:s64/64>>0"), IsTimestamp: true},
	)
	// q@0..16, ts@16..24, aligned to 16 gives 32.
	require.Equal(t, 32, l.ScanBytes())
	scan := make([]byte, 32)
	scan[3], scan[7], scan[11], scan[15] = 1, 2, 3, 4
	scan[16] = 9
	vals, ts, hasTS, err := l.Decode(scan)
	require.NoError(t, err)
	require.Equal(t, map[string]int64{"q#0": 1, "q#1": 2, "q#2": 3, "q#3": 4}, vals)
	require.Equal(t, int64(9), ts)
	require.True(t, hasTS)
}

func TestDecodeShiftAndMask(t *testing.T) {
	l := layout(t,
		ScanElement{Key: "u", Index: 0, Type: st(t, "le:u12/16>>4")},
		ScanElement{Key: "m", Index: 1, Type: st(t, "le:u12/16>>0")},
	)
	// 0xABC0 >> 4 = 0xABC. 0xF123 masked to 12 bits = 0x123.
	vals, _, _, err := l.Decode([]byte{0xC0, 0xAB, 0x23, 0xF1})
	require.NoError(t, err)
	require.Equal(t, map[string]int64{"u": 0xABC, "m": 0x123}, vals)
}

func TestDecodeSignExtensionOddBits(t *testing.T) {
	l := layout(t,
		ScanElement{Key: "a", Index: 0, Type: st(t, "le:s12/16>>4")},
		ScanElement{Key: "b", Index: 1, Type: st(t, "le:s12/16>>0")},
	)
	tests := []struct {
		name string
		scan []byte
		a, b int64
	}{
		{"negative one", []byte{0xF0, 0xFF, 0xFF, 0x0F}, -1, -1},
		{"min", []byte{0x00, 0x80, 0x00, 0x08}, -2048, -2048},
		{"max", []byte{0xF0, 0x7F, 0xFF, 0x07}, 2047, 2047},
		{"zero", []byte{0, 0, 0, 0}, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			vals, _, _, err := l.Decode(tc.scan)
			require.NoError(t, err)
			require.Equal(t, map[string]int64{"a": tc.a, "b": tc.b}, vals)
		})
	}
}

func TestDecodeSignExtensionOtherWidths(t *testing.T) {
	l := layout(t,
		ScanElement{Key: "s24", Index: 0, Type: st(t, "le:s24/32>>8")},
		ScanElement{Key: "s3", Index: 1, Type: st(t, "le:s3/8>>0")},
		ScanElement{Key: "u3", Index: 2, Type: st(t, "le:u3/8>>0")},
		ScanElement{Key: "s48", Index: 3, Type: st(t, "le:s48/64>>16")},
		ScanElement{Key: "u64", Index: 4, Type: st(t, "le:u64/64>>0")},
	)
	require.Equal(t, 24, l.ScanBytes())
	scan := []byte{
		0x00, 0x00, 0x00, 0x80, // s24 >>8 = 0x800000 -> -8388608
		0x07, 0x07, 0, 0, // s3 = 7 -> -1, u3 = 7
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x80, // s48 >>16: 0x8000_0000_0000>>... see below
		0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, // u64 wraps to -1
	}
	vals, _, _, err := l.Decode(scan)
	require.NoError(t, err)
	require.Equal(t, int64(-8388608), vals["s24"])
	require.Equal(t, int64(-1), vals["s3"])
	require.Equal(t, int64(7), vals["u3"])
	// 0x8000000000000000 >> 16 = 0x0000800000000000, masked to 48 bits, sign bit 47 set.
	require.Equal(t, int64(-(1 << 47)), vals["s48"])
	require.Equal(t, int64(-1), vals["u64"])
}

func TestDecodeBigEndian(t *testing.T) {
	l := layout(t,
		ScanElement{Key: "a", Index: 0, Type: st(t, "be:u16/16>>0")},
		ScanElement{Key: "b", Index: 1, Type: st(t, "be:s16/16>>0")},
		ScanElement{Key: "c", Index: 2, Type: st(t, "be:s32/32>>0")},
		ScanElement{Key: "s", Index: 3, Type: st(t, "be:u12/16>>4")},
		ScanElement{Key: "timestamp", Index: 4, Type: st(t, "be:s64/64>>0"), IsTimestamp: true},
	)
	scan := []byte{
		0x12, 0x34,
		0xFF, 0xFE,
		0xFF, 0xFF, 0xFF, 0xFD,
		0xAB, 0xC0,
		0, 0, 0, 0, 0, 0, // padding to the timestamp
		0, 0, 0, 0, 0, 0, 0x01, 0x00,
	}
	require.Equal(t, 24, l.ScanBytes())
	vals, ts, hasTS, err := l.Decode(scan)
	require.NoError(t, err)
	require.Equal(t, map[string]int64{"a": 0x1234, "b": -2, "c": -3, "s": 0xABC}, vals)
	require.Equal(t, int64(256), ts)
	require.True(t, hasTS)
}

func TestDecodeShortBuffer(t *testing.T) {
	l := layout(t,
		ScanElement{Key: "a", Index: 0, Type: st(t, "le:u32/32>>0")},
		ScanElement{Key: "b", Index: 1, Type: st(t, "le:u8/8>>0")},
	)
	require.Equal(t, 8, l.ScanBytes())
	for _, n := range []int{0, 5, 7} {
		_, _, _, err := l.Decode(make([]byte, n))
		require.Error(t, err, "len %d", n)
	}
	_, _, _, err := l.Decode(make([]byte, 8))
	require.NoError(t, err)
	// More than one scan is fine: only the first is decoded.
	_, _, _, err = l.Decode(make([]byte, 16))
	require.NoError(t, err)
}

func TestNewLayoutErrors(t *testing.T) {
	good := st(t, "le:u16/16>>0")
	ts := st(t, "le:s64/64>>0")
	tests := []struct {
		name  string
		elems []ScanElement
	}{
		{"empty", nil},
		{"empty key", []ScanElement{{Key: "", Index: 0, Type: good}}},
		{"negative index", []ScanElement{{Key: "a", Index: -1, Type: good}}},
		{"duplicate index", []ScanElement{{Key: "a", Index: 0, Type: good}, {Key: "b", Index: 0, Type: good}}},
		{"duplicate key", []ScanElement{{Key: "a", Index: 0, Type: good}, {Key: "a", Index: 1, Type: good}}},
		{"repeat key collision", []ScanElement{
			{Key: "a", Index: 0, Type: st(t, "le:u16/16X2>>0")},
			{Key: "a#1", Index: 1, Type: good},
		}},
		{"two timestamps", []ScanElement{
			{Key: "t1", Index: 0, Type: ts, IsTimestamp: true},
			{Key: "t2", Index: 1, Type: ts, IsTimestamp: true},
		}},
		{"timestamp repeat", []ScanElement{
			{Key: "t", Index: 0, Type: st(t, "le:s64/64X2>>0"), IsTimestamp: true},
		}},
		{"zero type", []ScanElement{{Key: "a", Index: 0}}},
		{"bits over storage", []ScanElement{{Key: "a", Index: 0, Type: ScanType{Bits: 17, StorageBits: 16, Repeat: 1}}}},
		{"odd storage", []ScanElement{{Key: "a", Index: 0, Type: ScanType{Bits: 12, StorageBits: 12, Repeat: 1}}}},
		{"shift too big", []ScanElement{{Key: "a", Index: 0, Type: ScanType{Bits: 8, StorageBits: 16, Repeat: 1, Shift: 16}}}},
		{"negative shift", []ScanElement{{Key: "a", Index: 0, Type: ScanType{Bits: 8, StorageBits: 16, Repeat: 1, Shift: -1}}}},
		{"zero repeat", []ScanElement{{Key: "a", Index: 0, Type: ScanType{Bits: 8, StorageBits: 16}}}},
		{"huge repeat", []ScanElement{{Key: "a", Index: 0, Type: ScanType{Bits: 8, StorageBits: 16, Repeat: 1 << 20}}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewLayout(tc.elems)
			require.Error(t, err)
		})
	}
}

func TestNewLayoutDoesNotModifyInput(t *testing.T) {
	elems := []ScanElement{
		{Key: "b", Index: 1, Type: st(t, "le:u16/16>>0")},
		{Key: "a", Index: 0, Type: st(t, "le:u16/16>>0")},
	}
	layout(t, elems...)
	require.Equal(t, "b", elems[0].Key)
}

func FuzzDecode(f *testing.F) {
	f.Add("le:s16/16>>0", "le:s64/64>>0", []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
	f.Add("be:u12/16X3>>4", "be:s32/32>>0", []byte{})
	f.Add("le:s3/8", "le:u64/64", make([]byte, 64))
	f.Fuzz(func(t *testing.T, a, b string, scan []byte) {
		ta, err := ParseScanType(a)
		if err != nil {
			return
		}
		tb, err := ParseScanType(b)
		if err != nil {
			return
		}
		l, err := NewLayout([]ScanElement{
			{Key: "a", Index: 0, Type: ta},
			{Key: "timestamp", Index: 1, Type: tb, IsTimestamp: tb.Repeat == 1},
		})
		if err != nil {
			return
		}
		vals, _, _, err := l.Decode(scan)
		if len(scan) < l.ScanBytes() {
			require.Error(t, err)
			return
		}
		require.NoError(t, err)
		require.NotEmpty(t, vals)
	})
}
