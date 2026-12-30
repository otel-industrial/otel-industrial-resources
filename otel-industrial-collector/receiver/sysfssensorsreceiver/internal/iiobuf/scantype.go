// Package iiobuf decodes the binary scans a Linux IIO device writes to
// /dev/iio:deviceX when its buffer is enabled. It only handles bytes and
// strings, so it builds and is tested on any platform.
package iiobuf

import (
	"errors"
	"fmt"
	"strings"
)

// maxRepeat bounds the repeat count. The kernel has no limit, but real
// drivers use small counts (a quaternion is 4), and a bound keeps a malformed
// type from allocating a huge layout.
const maxRepeat = 1024

// ScanType is a parsed scan_elements/*_type value:
//
//	[be|le]:[s|u]bits/storagebits[Xrepeat][>>shift]
//
// The kernel writes it in iio_show_fixed_type (drivers/iio/industrialio-buffer.c):
// "%s:%c%d/%dX%d>>%u" when repeat is above 1, else "%s:%c%d/%d>>%u". The shift
// is always present in the kernel's output, but it is optional here.
type ScanType struct {
	BigEndian   bool
	Signed      bool
	Bits        int
	StorageBits int
	Repeat      int // 1 when absent
	Shift       int
}

// ParseScanType parses a scan type, with or without a trailing newline.
// iioutils_get_type in tools/iio/iio_utils.c reads the same format with
// fscanf("%ce:%c%u/%u>>%u"). It ignores repeat, which the kernel (and so this
// parser) does not.
func ParseScanType(s string) (ScanType, error) {
	orig := s
	s = strings.TrimSuffix(s, "\n")
	fail := func(why string) (ScanType, error) {
		return ScanType{}, fmt.Errorf("iiobuf: scan type %q: %s", orig, why)
	}

	var t ScanType
	endian, rest, ok := strings.Cut(s, ":")
	switch {
	case !ok:
		return fail("missing ':'")
	case endian == "be":
		t.BigEndian = true
	case endian != "le":
		return fail("endianness is not be or le")
	}

	switch {
	case strings.HasPrefix(rest, "s"):
		t.Signed = true
	case !strings.HasPrefix(rest, "u"):
		return fail("sign is not s or u")
	}
	rest = rest[1:]

	rest, shift, hasShift := strings.Cut(rest, ">>")
	bits, storage, ok := strings.Cut(rest, "/")
	if !ok {
		return fail("missing '/'")
	}
	storage, repeat, hasRepeat := strings.Cut(storage, "X")

	var err error
	if t.Bits, err = parseUint(bits); err != nil {
		return fail("bits: " + err.Error())
	}
	if t.StorageBits, err = parseUint(storage); err != nil {
		return fail("storage bits: " + err.Error())
	}
	t.Repeat = 1
	if hasRepeat {
		if t.Repeat, err = parseUint(repeat); err != nil {
			return fail("repeat: " + err.Error())
		}
	}
	if hasShift {
		if t.Shift, err = parseUint(shift); err != nil {
			return fail("shift: " + err.Error())
		}
	}
	if err := t.validate(); err != nil {
		return fail(err.Error())
	}
	return t, nil
}

// parseUint parses decimal digits only, so a sign or a space is an error.
func parseUint(s string) (int, error) {
	if s == "" {
		return 0, errors.New("empty number")
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, errors.New("not a number")
		}
		n = n*10 + int(c-'0')
		if n > 1<<20 {
			return 0, errors.New("number too large")
		}
	}
	return n, nil
}

// validate checks that the type can be decoded into an int64.
func (t ScanType) validate() error {
	switch t.StorageBits {
	case 8, 16, 32, 64:
	default:
		return fmt.Errorf("storage bits %d is not 8, 16, 32 or 64", t.StorageBits)
	}
	if t.Bits < 1 || t.Bits > t.StorageBits {
		return fmt.Errorf("bits %d is not in 1..%d", t.Bits, t.StorageBits)
	}
	if t.Shift < 0 || t.Shift >= t.StorageBits {
		return fmt.Errorf("shift %d is not in 0..%d", t.Shift, t.StorageBits-1)
	}
	if t.Repeat < 1 || t.Repeat > maxRepeat {
		return fmt.Errorf("repeat %d is not in 1..%d", t.Repeat, maxRepeat)
	}
	return nil
}
