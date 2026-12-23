package bacnetreceiver

import (
	"fmt"

	"github.com/worldiety/bacnet/encoding"
)

// presentValue converts a Present_Value to a float64. Analog objects carry
// REAL (or DOUBLE), binary objects an ENUMERATED 0/1, multi-state objects an
// UNSIGNED state number.
func presentValue(v encoding.ApplicationValue) (float64, error) {
	switch x := v.(type) {
	case encoding.AppReal:
		return float64(x), nil
	case encoding.AppDouble:
		return float64(x), nil
	case encoding.AppEnum:
		return float64(x), nil
	case encoding.AppUnsignedInteger:
		return float64(x), nil
	case encoding.AppInteger:
		return float64(x), nil
	case encoding.AppBoolean:
		if x {
			return 1, nil
		}
		return 0, nil
	default:
		return 0, fmt.Errorf("unsupported Present_Value type %T", v)
	}
}

// statusFlags is the decoded BACnetStatusFlags bit string.
type statusFlags struct {
	InAlarm, Fault, Overridden, OutOfService bool
}

// decodeStatusFlags reads the four flags. The library keeps bits in
// transmission order, most significant first.
func decodeStatusFlags(v encoding.ApplicationValue) (statusFlags, error) {
	bs, ok := v.(encoding.AppBitString)
	if !ok || len(bs.Bits) < 4 {
		return statusFlags{}, fmt.Errorf("decoding Status_Flags: expected a bit string of 4 bits, got %T", v)
	}
	return statusFlags{
		InAlarm:      bs.Bits[0],
		Fault:        bs.Bits[1],
		Overridden:   bs.Bits[2],
		OutOfService: bs.Bits[3],
	}, nil
}

// decodeUnits converts a Units value to its standard name.
func decodeUnits(v encoding.ApplicationValue) (string, error) {
	e, ok := v.(encoding.AppEnum)
	if !ok {
		return "", fmt.Errorf("decoding Units: expected an enumerated value, got %T", v)
	}
	return unitName(uint32(e)), nil
}
