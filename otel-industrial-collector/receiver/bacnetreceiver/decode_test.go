package bacnetreceiver

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/worldiety/bacnet/encoding"
)

func TestPresentValue(t *testing.T) {
	tests := []struct {
		name string
		in   encoding.ApplicationValue
		want float64
	}{
		{"real", encoding.AppReal(-7.5), -7.5},
		{"double", encoding.AppDouble(42.25), 42.25},
		{"enumerated", encoding.AppEnum(1), 1},
		{"unsigned", encoding.AppUnsignedInteger(3), 3},
		{"signed", encoding.AppInteger(-4), -4},
		{"boolean true", encoding.AppBoolean(true), 1},
		{"boolean false", encoding.AppBoolean(false), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := presentValue(tt.in)
			require.NoError(t, err)
			assert.InDelta(t, tt.want, got, 1e-9)
		})
	}
	_, err := presentValue(encoding.AppCharacterString("x"))
	assert.ErrorContains(t, err, "unsupported Present_Value")
}

func TestDecodeStatusFlags(t *testing.T) {
	got, err := decodeStatusFlags(encoding.AppBitString{Bits: []bool{false, false, false, true}})
	require.NoError(t, err)
	assert.Equal(t, statusFlags{OutOfService: true}, got)

	got, err = decodeStatusFlags(encoding.AppBitString{Bits: []bool{true, true, false, false}})
	require.NoError(t, err)
	assert.Equal(t, statusFlags{InAlarm: true, Fault: true}, got)

	_, err = decodeStatusFlags(encoding.AppBitString{Bits: []bool{true}})
	assert.ErrorContains(t, err, "Status_Flags")
	_, err = decodeStatusFlags(encoding.AppEnum(1))
	assert.ErrorContains(t, err, "Status_Flags")
}

func TestDecodeUnits(t *testing.T) {
	got, err := decodeUnits(encoding.AppEnum(62))
	require.NoError(t, err)
	assert.Equal(t, "degrees-celsius", got)
	_, err = decodeUnits(encoding.AppReal(62))
	assert.ErrorContains(t, err, "Units")
}
