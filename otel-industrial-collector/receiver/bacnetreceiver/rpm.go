package bacnetreceiver

import (
	"context"
	"errors"
	"fmt"

	"github.com/worldiety/bacnet/apdu"
	"github.com/worldiety/bacnet/common/types"
)

// Reply size estimate for one ReadPropertyMultiple batch. The receiver sizes
// batches for a 480-octet APDU, which small BACnet/IP devices and routed
// MS/TP devices accept, and halves a batch whose reply still doesn't fit. The
// library doesn't send or accept segmented replies.
const (
	rpmMaxAPDU = 480
	// rpmACKHeader is the ComplexACK header: PDU type, invoke ID, service.
	rpmACKHeader = 3
	// rpmObjectOverhead is the object identifier (5) plus the
	// list-of-results opening and closing tags (2).
	rpmObjectOverhead = 7
	// rpmPropertyEstimate is the property identifier (2), the value's
	// opening and closing tags (2) and the largest value the receiver reads
	// (10, a DOUBLE with its tag). A property error is smaller.
	rpmPropertyEstimate = 14
)

var (
	// errBatchLimit means a poll needed more batches than allowed.
	errBatchLimit = errors.New("ReadPropertyMultiple batch limit reached")
	// errReplyTooBig is the error of every property of an object whose reply
	// doesn't fit one APDU on its own.
	errReplyTooBig = errors.New("reply too big for one APDU")
)

// propertyRead is one property from a reply. Raw is its encoded application
// value when Err is nil.
type propertyRead struct {
	ID  types.PropertyIdentifier
	Raw []byte
	Err error
}

// objectRead is one object's properties from a reply.
type objectRead struct {
	Object types.ObjectIdentifier
	Props  []propertyRead
}

// propertyError is a BACnet error the device returned for one property.
type propertyError struct {
	Class apdu.ErrorClass
	Code  apdu.ErrorCode
}

func (e propertyError) Error() string { return fmt.Sprintf("%v/%v", e.Class, e.Code) }

// rpmSender sends one ReadPropertyMultiple request.
type rpmSender func(ctx context.Context, specs []apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error)

// replyTooBig reports whether err says the reply needs segmentation. A peer
// says so with Abort reason segmentation-not-supported, which the library
// doesn't map to its own ErrSegmentationNotSupported, so both are checked.
func replyTooBig(err error) bool {
	var a apdu.RemoteAbortAPDU
	return errors.Is(err, apdu.ErrSegmentationNotSupported) ||
		(errors.As(err, &a) && a.AbortReason == apdu.AbortReasonSegmentationNotSupported)
}

// readBatched reads specs in batches sized for one APDU, halving a batch
// whose reply doesn't fit. Results keep the order of specs. Any error other
// than a too-big reply ends the read and is returned as is. At most
// maxBatches requests are sent.
func readBatched(ctx context.Context, send rpmSender, specs []apdu.ReadAccessSpecification, maxBatches int) ([]objectRead, error) {
	out := make([]objectRead, 0, len(specs))
	queue := planBatches(specs)
	for sent := 0; len(queue) > 0; sent++ {
		if sent == maxBatches {
			return nil, errBatchLimit
		}
		b := queue[0]
		queue = queue[1:]
		ack, err := send(ctx, b)
		switch {
		case err == nil:
			reads, err := fromACK(b, ack)
			if err != nil {
				return nil, err
			}
			out = append(out, reads...)
		case replyTooBig(err) && len(b) == 1:
			// One object's reply doesn't fit. That object's properties are
			// marked failed rather than read with ReadProperty. With the
			// conservative 480-octet estimate this is practically
			// unreachable: a real reply for one object's three properties is
			// about 32 octets.
			out = append(out, tooBig(b[0]))
		case replyTooBig(err):
			mid := len(b) / 2
			queue = append([][]apdu.ReadAccessSpecification{b[:mid], b[mid:]}, queue...)
		default:
			return nil, err
		}
	}
	return out, nil
}

// planBatches packs specs, in order, into batches whose estimated reply fits
// rpmMaxAPDU. Each batch holds at least one spec.
func planBatches(specs []apdu.ReadAccessSpecification) [][]apdu.ReadAccessSpecification {
	var (
		batches [][]apdu.ReadAccessSpecification
		start   int
		size    = rpmACKHeader
	)
	for i, s := range specs {
		est := rpmObjectOverhead + rpmPropertyEstimate*len(s.Properties)
		if i > start && size+est > rpmMaxAPDU {
			batches = append(batches, specs[start:i])
			start, size = i, rpmACKHeader
		}
		size += est
	}
	if start < len(specs) {
		batches = append(batches, specs[start:])
	}
	return batches
}

// fromACK converts the reply to batch b. A reply that doesn't answer the
// requested objects in order, or carries an undecodable property error, is
// malformed.
func fromACK(b []apdu.ReadAccessSpecification, ack apdu.ReadPropertyMultipleACK) ([]objectRead, error) {
	if len(ack.Results) != len(b) {
		return nil, fmt.Errorf("%w: ReadPropertyMultiple answered %d objects, asked %d", apdu.ErrDecodeFailure, len(ack.Results), len(b))
	}
	out := make([]objectRead, len(b))
	for i, r := range ack.Results {
		if r.ObjectIdentifier != b[i].ObjectIdentifier {
			return nil, fmt.Errorf("%w: ReadPropertyMultiple answered object %v, asked %v", apdu.ErrDecodeFailure, r.ObjectIdentifier, b[i].ObjectIdentifier)
		}
		o := objectRead{Object: r.ObjectIdentifier, Props: make([]propertyRead, len(r.Results))}
		for j, p := range r.Results {
			o.Props[j] = propertyRead{ID: p.PropertyIdentifier, Raw: p.PropertyValue}
			if p.Error != nil {
				class, code, err := p.DecodeError()
				if err != nil {
					return nil, err
				}
				o.Props[j] = propertyRead{ID: p.PropertyIdentifier, Err: propertyError{Class: class, Code: code}}
			}
		}
		out[i] = o
	}
	return out, nil
}

// tooBig marks every property of s as failed because the device's reply for
// s alone was too big to send.
func tooBig(s apdu.ReadAccessSpecification) objectRead {
	o := objectRead{Object: s.ObjectIdentifier, Props: make([]propertyRead, len(s.Properties))}
	for i, p := range s.Properties {
		o.Props[i] = propertyRead{ID: p.PropertyIdentifier, Err: errReplyTooBig}
	}
	return o
}
