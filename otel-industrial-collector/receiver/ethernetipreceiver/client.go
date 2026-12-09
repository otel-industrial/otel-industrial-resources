package ethernetipreceiver

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/danomagnum/gologix"
)

// cipClient is a narrow interface over the parts of gologix we use.
// Keeping this separate from gologix.Client lets us fake it in tests
// without a live PLC connection.
type cipClient interface {
	Connect() error
	Disconnect() error
	// Ping performs a lightweight round-trip to the device (EtherNet/IP
	// ListIdentity) to actively verify the connection is still alive,
	// rather than trusting a locally cached connected/disconnected flag.
	Ping() error
	ReadTag(tagName string) (float64, error)
	Identity() (deviceIdentity, error)
}

// deviceIdentity is the part of the CIP Identity Object the receiver reports.
type deviceIdentity struct {
	Manufacturer string
	ProductCode  string
	ProductName  string
	Revision     string
	SerialNumber string
}

// gologixClient adapts *gologix.Client to the cipClient interface.
type gologixClient struct {
	endpoint  string
	client    *gologix.Client
	connected bool
}

func newGologixClient(host string, port uint, timeout time.Duration) *gologixClient {
	client := gologix.NewClient(host)
	if port > 0 {
		client.Controller.Port = port
	}
	if timeout > 0 {
		client.SocketTimeout = timeout
	}
	return &gologixClient{
		endpoint: host,
		client:   client,
	}
}

func (c *gologixClient) Connect() error {
	if err := c.client.Connect(); err != nil {
		c.connected = false
		return fmt.Errorf("connecting to %s: %w", c.endpoint, err)
	}
	c.connected = true
	return nil
}

func (c *gologixClient) Disconnect() error {
	err := c.client.Disconnect()
	c.connected = false
	return err
}

// Ping actively checks the connection by issuing a ListIdentity request.
// A cached "connected" flag can go stale if the socket drops between
// scrapes, so this performs a real round-trip on every call instead.
func (c *gologixClient) Ping() error {
	// Unlike Read, gologix's ListIdentity writes to the socket without
	// checking that one exists, so it panics after a failed Connect (#54).
	if !c.client.Connected() {
		c.connected = false
		return fmt.Errorf("pinging %s: not connected", c.endpoint)
	}
	if _, err := c.client.ListIdentity(); err != nil {
		c.connected = false
		return fmt.Errorf("pinging %s: %w", c.endpoint, err)
	}
	c.connected = true
	return nil
}

// Identity reads the CIP Identity Object (class 0x01, instance 1) over the
// open connection. Unlike ListIdentity, which answers for the module the
// socket reaches (the Ethernet module in a ControlLogix chassis), this goes
// down the connection path to the controller itself. It uses one
// Get_Attribute_Single per attribute because gologix has no
// Get_Attributes_All client call.
func (c *gologixClient) Identity() (deviceIdentity, error) {
	var vendor, productCode uint16
	var rev [2]uint8 // major, minor
	var serial uint32
	for _, a := range []struct {
		attr gologix.CIPAttribute
		dst  any
	}{{1, &vendor}, {3, &productCode}, {4, &rev}, {6, &serial}} {
		item, err := c.identityAttr(a.attr)
		if err != nil {
			return deviceIdentity{}, err
		}
		if err := item.DeSerialize(a.dst); err != nil {
			return deviceIdentity{}, fmt.Errorf("decoding identity attribute %d: %w", a.attr, err)
		}
	}
	name, err := c.productName()
	if err != nil {
		return deviceIdentity{}, err
	}
	return deviceIdentity{
		Manufacturer: vendorName(vendor),
		ProductCode:  strconv.Itoa(int(productCode)),
		ProductName:  name,
		Revision:     fmt.Sprintf("%d.%d", rev[0], rev[1]),
		SerialNumber: fmt.Sprintf("%08X", serial),
	}, nil
}

// vendorName names a CIP vendor ID. gologix answers "Reserved" for an ID it
// does not know, so that case reports the number instead.
func vendorName(id uint16) string {
	if name := gologix.VendorId(id).Name(); name != "Reserved" {
		return name
	}
	return "vendor " + strconv.Itoa(int(id))
}

// identityAttr reads one Identity Object attribute. gologix's GetAttrSingle
// does not check the reply status, so a device that rejects the request
// (attribute or service not supported) would come back as empty data.
func (c *gologixClient) identityAttr(attr gologix.CIPAttribute) (*gologix.CIPItem, error) {
	item, err := c.client.GetAttrSingle(gologix.CipObject_Identity, 1, attr)
	if err != nil {
		return nil, fmt.Errorf("reading identity attribute %d: %w", attr, err)
	}
	if err := replyStatus(item); err != nil {
		return nil, fmt.Errorf("reading identity attribute %d: %w", attr, err)
	}
	return item, nil
}

// replyStatus checks the CIP general status in a reply whose header gologix
// has already consumed: sequence count (2), service (1), reserved (1), then
// the general status byte at offset 4.
func replyStatus(item *gologix.CIPItem) error {
	if len(item.Data) < 6 {
		return fmt.Errorf("reply too short: %d bytes", len(item.Data))
	}
	if st := item.Data[4]; st != 0 {
		return fmt.Errorf("device returned CIP status %v", gologix.CIPStatus(st))
	}
	return nil
}

// productName reads attribute 7, the product name.
func (c *gologixClient) productName() (string, error) {
	item, err := c.identityAttr(7)
	if err != nil {
		return "", err
	}
	name, err := shortString(item)
	if err != nil {
		return "", fmt.Errorf("decoding identity attribute 7: %w", err)
	}
	return name, nil
}

// shortString decodes a CIP SHORT_STRING: a length byte, then the text.
func shortString(item *gologix.CIPItem) (string, error) {
	n, err := item.Byte()
	if err != nil {
		return "", err
	}
	name := make([]byte, n)
	if err := item.DeSerialize(&name); err != nil {
		return "", err
	}
	return string(name), nil
}

// ReadTag reads a single tag with one request and returns its value as a
// float64. gologix decodes the value by the CIP type the controller reports,
// so any atomic type can be read without knowing it in advance.
//
// A bit tag such as Status.3 is the exception. gologix drops the bit number
// from the request and returns the whole word, so ReadTag extracts the bit
// itself. gologix's own extraction (asking for a BOOL) reports 0 for a bit
// past the word's width and fails on every SINT.
func (c *gologixClient) ReadTag(tagName string) (float64, error) {
	bit, isBit, err := parseBitTag(tagName)
	if err != nil {
		return 0, fmt.Errorf("reading tag %q: %w", tagName, err)
	}
	v, err := c.client.Read_single(tagName, gologix.CIPTypeUnknown, 1)
	if err != nil {
		return 0, fmt.Errorf("reading tag %q: %w", tagName, err)
	}
	if isBit {
		f, err := bitOf(v, bit)
		if err != nil {
			return 0, fmt.Errorf("reading tag %q: %w", tagName, err)
		}
		return f, nil
	}
	f, ok := toFloat64(v)
	if !ok {
		return 0, fmt.Errorf("reading tag %q: unsupported type %T, only atomic types can be read", tagName, v)
	}
	return f, nil
}

// parseBitTag applies gologix's bit-access rule: any dotted part that parses
// as an integer up to 31 is a bit number, and gologix drops it from the
// request. Only a final part from 0 to 31 is a real bit access; anywhere else,
// or negative, gologix would silently read a different tag, so it is an error.
func parseBitTag(tagName string) (bit int, isBit bool, err error) {
	parts := strings.Split(tagName, ".")
	for i, part := range parts {
		if strings.HasSuffix(part, "]") {
			continue
		}
		n, convErr := strconv.Atoi(part)
		if convErr != nil || n > 31 {
			continue
		}
		if i == 0 || i != len(parts)-1 || n < 0 {
			return 0, false, fmt.Errorf("bit number %q must be 0 to 31 and the last part of the tag name", part)
		}
		return n, true, nil
	}
	return 0, false, nil
}

// bitOf returns one bit of an integer word as 1 or 0, refusing a bit past the
// word's width.
func bitOf(v any, bit int) (float64, error) {
	var word uint64
	var width int
	switch x := v.(type) {
	case int8:
		word, width = uint64(uint8(x)), 8
	case uint8:
		word, width = uint64(x), 8
	case int16:
		word, width = uint64(uint16(x)), 16
	case uint16:
		word, width = uint64(x), 16
	case int32:
		word, width = uint64(uint32(x)), 32
	case uint32:
		word, width = uint64(x), 32
	case int64:
		word, width = uint64(x), 64
	case uint64:
		word, width = x, 64
	default:
		return 0, fmt.Errorf("bit access needs an integer tag, got %T", v)
	}
	if bit >= width {
		return 0, fmt.Errorf("bit %d is past the %d-bit width of the tag", bit, width)
	}
	return float64(word >> bit & 1), nil
}

// toFloat64 converts a decoded atomic CIP value. Structs, strings and arrays
// arrive as other Go types and are rejected.
func toFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int8:
		return float64(x), true
	case uint8:
		return float64(x), true
	case int16:
		return float64(x), true
	case uint16:
		return float64(x), true
	case int32:
		return float64(x), true
	case uint32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint64:
		return float64(x), true
	case float32:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}
