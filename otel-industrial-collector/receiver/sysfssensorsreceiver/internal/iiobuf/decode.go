package iiobuf

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strconv"
)

// ScanElement is one enabled scan element.
type ScanElement struct {
	Key         string // channel key matching sysfs.Channel.Key
	Index       int    // scan_elements/*_index
	Type        ScanType
	IsTimestamp bool
}

// placed is an element with its byte offset in the scan.
type placed struct {
	ScanElement
	offset int // of the first value
	width  int // bytes of one value, storagebits/8
	keys   []string
}

// Layout is the byte layout of one scan of the enabled elements.
type Layout struct {
	elems     []placed
	scanBytes int
}

// slotBytes is the space and alignment of an element, as
// iio_storage_bytes_for_si in drivers/iio/industrialio-buffer.c: storagebits/8,
// times repeat rounded up to a power of two when repeat is above 1. The values
// of a repeated element are packed at storagebits/8 each from the start of the
// slot, and the slot's tail is padding.
func slotBytes(t ScanType) int {
	n := 1
	for n < t.Repeat {
		n <<= 1
	}
	return t.StorageBits / 8 * n
}

// align rounds n up to a multiple of a, a power of two (the kernel's ALIGN).
func align(n, a int) int { return (n + a - 1) &^ (a - 1) }

// NewLayout orders the elements by Index and computes their offsets as
// iio_compute_scan_bytes does (drivers/iio/industrialio-buffer.c). Each
// element, in index order, is aligned to its own slot size, and the timestamp
// is placed after the others the same way. The scan size is the end aligned to
// the largest slot, so that the next scan's elements stay aligned. The
// userspace reference (size_from_channelarray in tools/iio/iio_generic_buffer.c)
// does the same but ignores repeat, which the kernel counts.
func NewLayout(elems []ScanElement) (Layout, error) {
	if len(elems) == 0 {
		return Layout{}, errors.New("iiobuf: no scan elements")
	}
	sorted := make([]ScanElement, len(elems))
	copy(sorted, elems)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Index < sorted[j].Index })

	// The kernel puts the timestamp last whatever its index, so it is placed
	// after the other elements.
	var l Layout
	var ts *ScanElement
	indexes := map[int]bool{}
	keys := map[string]bool{}
	bytes, largest := 0, 0
	place := func(e ScanElement) {
		slot := slotBytes(e.Type)
		bytes = align(bytes, slot)
		p := placed{ScanElement: e, offset: bytes, width: e.Type.StorageBits / 8}
		bytes += slot
		largest = max(largest, slot)
		l.elems = append(l.elems, p)
	}
	for i := range sorted {
		e := sorted[i]
		if e.Key == "" {
			return Layout{}, errors.New("iiobuf: scan element with an empty key")
		}
		if e.Index < 0 {
			return Layout{}, fmt.Errorf("iiobuf: %s: negative scan index %d", e.Key, e.Index)
		}
		if indexes[e.Index] {
			return Layout{}, fmt.Errorf("iiobuf: duplicate scan index %d", e.Index)
		}
		indexes[e.Index] = true
		if err := e.Type.validate(); err != nil {
			return Layout{}, fmt.Errorf("iiobuf: %s: %w", e.Key, err)
		}
		names := []string{e.Key}
		if e.IsTimestamp {
			if ts != nil {
				return Layout{}, errors.New("iiobuf: more than one timestamp element")
			}
			if e.Type.Repeat != 1 {
				return Layout{}, fmt.Errorf("iiobuf: %s: a timestamp cannot repeat", e.Key)
			}
			ts = &sorted[i]
		} else if e.Type.Repeat > 1 {
			names = names[:0]
			for r := 0; r < e.Type.Repeat; r++ {
				names = append(names, e.Key+"#"+strconv.Itoa(r))
			}
		}
		for _, n := range names {
			if keys[n] {
				return Layout{}, fmt.Errorf("iiobuf: duplicate key %q", n)
			}
			keys[n] = true
		}
		if !e.IsTimestamp {
			place(e)
			l.elems[len(l.elems)-1].keys = names
		}
	}
	if ts != nil {
		place(*ts)
	}
	l.scanBytes = align(bytes, largest)
	return l, nil
}

// ScanBytes is the size of one scan, including padding.
func (l Layout) ScanBytes() int { return l.scanBytes }

// Decode decodes the first scan in the buffer into raw integer values per
// key. A repeated element gives key#0 to key#n-1. The timestamp, in
// nanoseconds, is returned apart from the values. Bytes past ScanBytes are
// ignored. An unsigned 64-bit value above the int64 range wraps.
func (l Layout) Decode(scan []byte) (values map[string]int64, ts int64, hasTS bool, err error) {
	if len(scan) < l.scanBytes {
		return nil, 0, false, fmt.Errorf("iiobuf: scan is %d bytes, want %d", len(scan), l.scanBytes)
	}
	values = make(map[string]int64, len(l.elems))
	for _, e := range l.elems {
		if e.IsTimestamp {
			ts, hasTS = e.decode(scan[e.offset:]), true
			continue
		}
		for i, k := range e.keys {
			values[k] = e.decode(scan[e.offset+i*e.width:])
		}
	}
	return values, ts, hasTS, nil
}

// decode reads one value from the start of b, as the print*byte functions in
// tools/iio/iio_generic_buffer.c do: swap to host order, shift right first to
// avoid sign extension of left-aligned data, mask to the bits used, then
// sign-extend from the top used bit when the type is signed.
func (e placed) decode(b []byte) int64 {
	var order binary.ByteOrder = binary.LittleEndian
	if e.Type.BigEndian {
		order = binary.BigEndian
	}
	var v uint64
	switch e.width {
	case 1:
		v = uint64(b[0])
	case 2:
		v = uint64(order.Uint16(b))
	case 4:
		v = uint64(order.Uint32(b))
	default:
		v = order.Uint64(b)
	}
	v >>= e.Type.Shift
	unused := uint(64 - e.Type.Bits)
	v = v << unused >> unused // the mask: iioutils_get_type's (1 << bits) - 1
	if e.Type.Signed {
		return int64(v<<unused) >> unused
	}
	return int64(v)
}
