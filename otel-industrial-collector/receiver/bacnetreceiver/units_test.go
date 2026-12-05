package bacnetreceiver

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestUnitName(t *testing.T) {
	tests := map[uint32]string{
		62:    "degrees-celsius",
		63:    "kelvin",
		64:    "degrees-fahrenheit",
		29:    "percent-relative-humidity",
		98:    "percent",
		95:    "no-units",
		48:    "kilowatts",
		122:   "kilohms",
		141:   "watts-per-square-meter-kelvin",
		203:   "watt-reactive-hours",
		234:   "pH",
		244:   "megavolt-ampere-reactive-hours",
		105:   "currency1",
		47925: "gigajoules",
		300:   "300",   // reserved, unassigned
		60000: "60000", // proprietary
	}
	for code, want := range tests {
		assert.Equal(t, want, unitName(code), "code %d", code)
	}
}

func TestUnitNamesAreHyphenatedLowercase(t *testing.T) {
	for code, name := range unitNames {
		if code == 234 {
			// "pH" is the standard's spelling and is the one name with a capital letter.
			continue
		}
		assert.Regexp(t, `^[a-z0-9]+(-[a-z0-9]+)*$`, name, "code %d", code)
	}
	assert.Len(t, unitNames, 427)
}
