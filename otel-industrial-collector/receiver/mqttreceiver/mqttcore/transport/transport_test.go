package transport

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMatchFilter(t *testing.T) {
	cases := []struct {
		filter, topic string
		want          bool
	}{
		{"a/b", "a/b", true},
		{"a/b", "a/c", false},
		{"a/+", "a/b", true},
		{"a/+", "a/b/c", false},
		{"a/+/c", "a/b/c", true},
		{"a/#", "a", true},
		{"a/#", "a/b/c", true},
		{"#", "a/b", true},
		{"+/+", "a/b", true},
		{"+", "a/b", false},
		{"#", "$SYS/x", false},
		{"+/x", "$SYS/x", false},
		{"$SYS/#", "$SYS/x", true},
		{"spBv1.0/#", "spBv1.0/g/NDATA/n", true},
		{"spBv1.0/#", "STATE/host", false},
		{"$share/grp/a/+", "a/b", true},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, MatchFilter(c.filter, c.topic), "%s vs %s", c.filter, c.topic)
	}
}
