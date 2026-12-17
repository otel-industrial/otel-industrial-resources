// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mqttcore

import (
	"fmt"
	"strings"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/ianaindex"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// The charset names and their meaning follow the tcplog receiver: they are
// copied from contrib's internal/coreinternal/textutils at v0.167.0, which
// cannot be imported from outside contrib.
var charsetOverrides = map[string]encoding.Encoding{
	"utf-16":    unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM),
	"utf16":     unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM),
	"utf-8":     unicode.UTF8,
	"utf8":      unicode.UTF8,
	"utf-8-raw": utf8Raw{},
	"utf8-raw":  utf8Raw{},
	"ascii":     unicode.UTF8,
	"us-ascii":  unicode.UTF8,
	"nop":       encoding.Nop,
	"":          unicode.UTF8,
}

// lookupCharset returns the charset for a raw passthrough encoding name.
func lookupCharset(name string) (encoding.Encoding, error) {
	if e, ok := charsetOverrides[strings.ToLower(name)]; ok {
		return e, nil
	}
	e, err := ianaindex.IANA.Encoding(name)
	if err != nil || e == nil {
		return nil, fmt.Errorf("unsupported charset %q", name)
	}
	return e, nil
}

// utf8Raw is UTF-8 without replacing invalid sequences.
type utf8Raw struct{}

func (utf8Raw) NewDecoder() *encoding.Decoder { return &encoding.Decoder{Transformer: transform.Nop} }
func (utf8Raw) NewEncoder() *encoding.Encoder { return &encoding.Encoder{Transformer: transform.Nop} }
