package bacnetreceiver

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/worldiety/bacnet/apdu"
	"github.com/worldiety/bacnet/common/types"
	"github.com/worldiety/bacnet/encoding"
)

func pvSpec(t *testing.T, instance uint32, props ...types.PropertyIdentifier) apdu.ReadAccessSpecification {
	t.Helper()
	if len(props) == 0 {
		props = []types.PropertyIdentifier{types.PropertyIdentifierPresentValue}
	}
	refs := make([]apdu.PropertyReference, len(props))
	for i, p := range props {
		refs[i] = apdu.PropertyReference{PropertyIdentifier: p}
	}
	return apdu.ReadAccessSpecification{ObjectIdentifier: testOID(t, types.ObjectTypeAnalogValue, instance), Properties: refs}
}

func encoded(t *testing.T, v encoding.ApplicationValue) []byte {
	t.Helper()
	b, err := encoding.EncodeApplicationValue(v)
	require.NoError(t, err)
	return b
}

// echoACK answers every property of every spec with REAL(instance).
func echoACK(t *testing.T, specs []apdu.ReadAccessSpecification) apdu.ReadPropertyMultipleACK {
	t.Helper()
	var ack apdu.ReadPropertyMultipleACK
	for _, s := range specs {
		r := apdu.ReadAccessResult{ObjectIdentifier: s.ObjectIdentifier}
		for _, p := range s.Properties {
			r.Results = append(r.Results, apdu.ReadPropertyResult{
				PropertyIdentifier: p.PropertyIdentifier,
				PropertyValue:      encoded(t, encoding.AppReal(float32(s.ObjectIdentifier.Instance()))),
			})
		}
		ack.Results = append(ack.Results, r)
	}
	return ack
}

func TestReadBatchedSplitsLargeLists(t *testing.T) {
	specs := make([]apdu.ReadAccessSpecification, 40)
	for i := range specs {
		specs[i] = pvSpec(t, uint32(i), types.PropertyIdentifierPresentValue, types.PropertyIdentifierStatusFlags, types.PropertyIdentifierUnits)
	}
	var sizes []int
	send := func(_ context.Context, b []apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error) {
		sizes = append(sizes, len(b))
		return echoACK(t, b), nil
	}
	got, err := readBatched(context.Background(), send, specs, 2*len(specs)+8)
	require.NoError(t, err)
	require.Len(t, got, 40)
	assert.Greater(t, len(sizes), 1, "40 objects with 3 properties must not fit one 480-octet reply")
	for i, o := range got {
		assert.Equal(t, specs[i].ObjectIdentifier, o.Object, "order kept")
		require.Len(t, o.Props, 3)
	}
}

func TestReadBatchedHalvesOnTooBig(t *testing.T) {
	tooBig := []error{
		apdu.RemoteAbortAPDU{AbortReason: apdu.AbortReasonSegmentationNotSupported},
		fmt.Errorf("decode: %w", apdu.ErrSegmentationNotSupported),
	}
	for _, tb := range tooBig {
		t.Run(tb.Error(), func(t *testing.T) {
			specs := []apdu.ReadAccessSpecification{pvSpec(t, 1), pvSpec(t, 2), pvSpec(t, 3), pvSpec(t, 4)}
			var sizes []int
			send := func(_ context.Context, b []apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error) {
				sizes = append(sizes, len(b))
				if len(b) > 1 {
					return apdu.ReadPropertyMultipleACK{}, tb
				}
				return echoACK(t, b), nil
			}
			got, err := readBatched(context.Background(), send, specs, 2*len(specs)+8)
			require.NoError(t, err)
			assert.Equal(t, []int{4, 2, 1, 1, 2, 1, 1}, sizes)
			for i, o := range got {
				assert.Equal(t, specs[i].ObjectIdentifier, o.Object)
				require.NoError(t, o.Props[0].Err)
			}
		})
	}
}

func TestReadBatchedOneObjectTooBigFailsOnlyThatObject(t *testing.T) {
	specs := []apdu.ReadAccessSpecification{pvSpec(t, 1), pvSpec(t, 2)}
	send := func(_ context.Context, b []apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error) {
		if len(b) > 1 || b[0].ObjectIdentifier.Instance() == 2 {
			return apdu.ReadPropertyMultipleACK{}, apdu.RemoteAbortAPDU{AbortReason: apdu.AbortReasonSegmentationNotSupported}
		}
		return echoACK(t, b), nil
	}
	got, err := readBatched(context.Background(), send, specs, 2*len(specs)+8)
	require.NoError(t, err)
	require.NoError(t, got[0].Props[0].Err)
	assert.ErrorIs(t, got[1].Props[0].Err, errReplyTooBig)
}

func TestReadBatchedLimit(t *testing.T) {
	specs := []apdu.ReadAccessSpecification{pvSpec(t, 1), pvSpec(t, 2)}
	send := func(context.Context, []apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error) {
		return apdu.ReadPropertyMultipleACK{}, apdu.RemoteAbortAPDU{AbortReason: apdu.AbortReasonSegmentationNotSupported}
	}
	_, err := readBatched(context.Background(), send, specs, 1)
	assert.ErrorIs(t, err, errBatchLimit)
}

func TestReadBatchedPropertyError(t *testing.T) {
	specs := []apdu.ReadAccessSpecification{pvSpec(t, 1, types.PropertyIdentifierPresentValue, types.PropertyIdentifierUnits)}
	send := func(context.Context, []apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error) {
		return apdu.ReadPropertyMultipleACK{Results: []apdu.ReadAccessResult{{
			ObjectIdentifier: specs[0].ObjectIdentifier,
			Results: []apdu.ReadPropertyResult{
				{PropertyIdentifier: types.PropertyIdentifierPresentValue, PropertyValue: encoded(t, encoding.AppReal(1))},
				// error-class property (2), error-code unknown-property (32)
				{PropertyIdentifier: types.PropertyIdentifierUnits, Error: []byte{0x91, 0x02, 0x91, 0x20}},
			},
		}}}, nil
	}
	got, err := readBatched(context.Background(), send, specs, 10)
	require.NoError(t, err)
	require.NoError(t, got[0].Props[0].Err)
	var pe propertyError
	require.ErrorAs(t, got[0].Props[1].Err, &pe)
	assert.Equal(t, apdu.ErrorClassProperty, pe.Class)
	assert.Equal(t, apdu.ErrorCodePropertyUnknownProperty, pe.Code)
}

func TestReadBatchedMalformedReplies(t *testing.T) {
	specs := []apdu.ReadAccessSpecification{pvSpec(t, 1)}
	tests := map[string]apdu.ReadPropertyMultipleACK{
		"missing object": {},
		"other object":   {Results: []apdu.ReadAccessResult{{ObjectIdentifier: testOID(t, types.ObjectTypeAnalogValue, 9)}}},
		"bad error payload": {Results: []apdu.ReadAccessResult{{
			ObjectIdentifier: specs[0].ObjectIdentifier,
			Results:          []apdu.ReadPropertyResult{{PropertyIdentifier: types.PropertyIdentifierPresentValue, Error: []byte{0xFF}}},
		}}},
	}
	for name, ack := range tests {
		t.Run(name, func(t *testing.T) {
			send := func(context.Context, []apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error) {
				return ack, nil
			}
			_, err := readBatched(context.Background(), send, specs, 10)
			assert.ErrorIs(t, err, apdu.ErrDecodeFailure)
		})
	}
}

func TestReadBatchedPassesOtherErrors(t *testing.T) {
	boom := errors.New("socket closed")
	send := func(context.Context, []apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error) {
		return apdu.ReadPropertyMultipleACK{}, boom
	}
	_, err := readBatched(context.Background(), send, []apdu.ReadAccessSpecification{pvSpec(t, 1)}, 10)
	assert.ErrorIs(t, err, boom)
}
