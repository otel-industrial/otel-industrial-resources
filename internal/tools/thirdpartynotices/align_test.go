package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/licensecheck"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every license pattern licensecheck has compiles.
func TestPatternsCompile(t *testing.T) {
	n := 0
	for _, l := range licensecheck.BuiltinLicenses() {
		if l.LRE == "" {
			continue
		}
		ps, err := patternsFor(l.ID)
		require.NoError(t, err)
		require.NotEmpty(t, ps, l.ID)
		n++
	}
	assert.Greater(t, n, 300)
}

// Every slot of every license the gate allows, on the allow-list or by an
// exception, has a rule, and every rule is for a slot licensecheck has.
func TestSlotRulesCoverAllowedLicenses(t *testing.T) {
	ids := map[string]bool{}
	for id := range allowed {
		ids[id] = true
	}
	for _, ex := range exceptions {
		for _, id := range ex.Licenses {
			ids[id] = true
		}
	}
	for id := range ids {
		ps, err := patternsFor(id)
		require.NoError(t, err)
		for _, p := range ps {
			for _, s := range p.slots {
				assert.NotNil(t, slotRule(s), "%s: slot __%d__ after %q has no rule", id, s.n, s.before)
			}
		}
	}
	all := map[string]bool{}
	for _, l := range licensecheck.BuiltinLicenses() {
		ps, err := patternsFor(l.ID)
		require.NoError(t, err)
		for _, p := range ps {
			for _, s := range p.slots {
				all[s.before] = true
			}
		}
	}
	for before := range slotRules {
		assert.True(t, all[before], "rule for %q matches no slot", before)
	}
}

// The standard texts align with their patterns word for word: every word
// is a word of the pattern, or a copyright statement before it or in a
// slot, never an extra word.
func TestStandardTextsAlign(t *testing.T) {
	var files []string
	for _, glob := range []string{"testdata/*.txt", "texts/*.txt"} {
		m, err := filepath.Glob(glob)
		require.NoError(t, err)
		files = append(files, m...)
	}
	for _, f := range files {
		if strings.Contains(f, "commons-clause") || strings.Contains(f, "noncommercial") {
			continue
		}
		t.Run(f, func(t *testing.T) {
			data, err := os.ReadFile(f)
			require.NoError(t, err)
			for _, m := range licensecheck.Scan(data).Match {
				sps, ok, err := spans(data, m)
				require.NoError(t, err)
				if !ok {
					continue
				}
				for _, sp := range sps {
					assert.NotEqual(t, roleExtra, sp.role, "%s: extra words %q", m.ID, sp.text)
				}
			}
		})
	}
}
