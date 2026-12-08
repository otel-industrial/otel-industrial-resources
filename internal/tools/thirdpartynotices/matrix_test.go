package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The copyright probe matrix: every license fixture, with and without a
// title, crossed with every placement of a copyright statement and every
// form one can take. A restrictive statement must fail in every cell, and a
// harmless one must pass. A new fixture, placement or form is one line.

type matrixLicense struct {
	name, file, strip, id string
	title                 string // "" for a license whose text starts with its title
	first                 string // where the license's own text starts
	nameSlot              string // text a name slot follows, if the license has one
}

var matrixLicenses = []matrixLicense{
	{name: "mit", file: "mit.txt", strip: "The MIT License (MIT)\n\n", id: "MIT", title: "MIT License", first: "Permission is hereby granted"},
	{name: "isc", file: "isc.txt", strip: "ISC License\n\n", id: "ISC", title: "ISC License", first: "Permission to use"},
	{name: "bsd2", file: "bsd-2-clause.txt", id: "BSD-2-Clause", title: "BSD 2-Clause License", first: "Redistribution and use"},
	{name: "bsd3", file: "bsd-3-clause.txt", id: "BSD-3-Clause", title: "BSD 3-Clause License", first: "Redistribution and use", nameSlot: "Neither the name of Google LLC"},
	{name: "apache", file: "apache-2.0.txt", id: "Apache-2.0", first: "Apache License"},
}

// Each form is how a statement starts; the holder follows.
var matrixForms = map[string]string{
	"Copyright":    "Copyright 2024 Acme",
	"COPYRIGHT":    "COPYRIGHT 2024 ACME",
	"copyright-yr": "copyright 2024 acme",
	"copyright-no": "copyright acme",
	"(c)":          "(c) 2024 Acme",
	"(C)":          "(C) 2024 Acme",
	"©":            "© 2024 Acme",
	"Copyright(c)": "Copyright (c) 2024 Acme",
	"Copyright(C)": "Copyright (C) 2024 Acme",
	"Copyright©":   "Copyright © 2024 Acme",
	"bullet":       "• Copyright 2024 Acme",
	"dash-bullet":  "- Copyright 2024 Acme",
	"star-bullet":  "* Copyright 2024 Acme",
	"nbsp":         "Copyright 2024 Acme",
	"zero-width":   "​Copy​right 2024​ Acme",
	"COPYRIGHT(C)": "COPYRIGHT (C) 2024 ACME",
	"lower-(c)-yr": "copyright (c) 2024 acme",
}

// Each placement puts a statement into a license text: line is the
// statement on one line, wrapped the same over two lines.
type matrixPlacement struct {
	name  string
	apply func(l matrixLicense, text, line, wrapped string) (string, bool)
}

func insertBefore(text, at, s string) string { return strings.Replace(text, at, s+at, 1) }

var matrixPlacements = []matrixPlacement{
	{"own-line", func(l matrixLicense, text, line, _ string) (string, bool) {
		return insertBefore(text, l.first, line+"\n"), true
	}},
	{"same-line", func(l matrixLicense, text, line, _ string) (string, bool) {
		return insertBefore(text, l.first, line+" "), true
	}},
	{"wrapped", func(l matrixLicense, text, _, wrapped string) (string, bool) {
		return insertBefore(text, l.first, wrapped), true
	}},
	{"title-prefix", func(l matrixLicense, text, line, _ string) (string, bool) {
		title := l.title
		if title == "" {
			title = l.first
		}
		return insertBefore(text, l.first, title+" "+line+" "), true
	}},
	{"own-paragraph", func(l matrixLicense, text, line, _ string) (string, bool) {
		return insertBefore(text, l.first, "\n\n"+line+"\n\n"), true
	}},
	{"next-paragraph", func(l matrixLicense, text, _, wrapped string) (string, bool) {
		// The statement's second line as a paragraph of its own, with no
		// copyright form in it.
		return insertBefore(text, l.first, "\n\n"+strings.Replace(wrapped, "\n", "\n\n", 1)+"\n"), true
	}},
	{"name-slot", func(l matrixLicense, text, line, _ string) (string, bool) {
		if l.nameSlot == "" {
			return "", false
		}
		return strings.Replace(text, l.nameSlot, l.nameSlot+", "+strings.TrimSuffix(line, ".")+",", 1), true
	}},
}

type matrixText struct {
	name, text string
	l          matrixLicense
}

// matrixTexts returns each license fixture, untitled and titled.
func matrixTexts(t *testing.T) []matrixText {
	var out []matrixText
	for _, l := range matrixLicenses {
		base := strings.TrimPrefix(readTestdata(t, l.file), l.strip)
		require.Contains(t, base, l.first, l.name)
		if l.nameSlot != "" {
			require.Contains(t, base, l.nameSlot, l.name)
		}
		out = append(out, matrixText{l.name, base, l})
		if l.title != "" {
			out = append(out, matrixText{l.name + "+title", l.title + "\n\n" + base, l})
		}
	}
	return out
}

// harmlessLimits are cells where a harmless statement is reported for
// review, and the test asserts it is, by placement: a name slot can absorb the license words after it
// ("nor the names of its contributors may be"), so a statement there runs
// into them and cannot be told apart from one with terms. Failing those is
// the safe direction.
var harmlessLimits = map[string]string{
	"name-slot": "a statement in a name slot runs into license words the slot can also absorb",
}

func TestCopyrightMatrix(t *testing.T) {
	texts := matrixTexts(t)
	cells, limited := 0, 0
	for _, tx := range texts {
		for _, p := range matrixPlacements {
			for fname, form := range matrixForms {
				for _, restricted := range []bool{true, false} {
					line, wrapped := form+".", form+",\nAll rights reserved.\n"
					kind := "harmless"
					if restricted {
						line, wrapped = form+", for non-commercial use only.", form+",\nfor non-commercial use only.\n"
						kind = "restricted"
					}
					text, ok := p.apply(tx.l, tx.text, line, wrapped)
					if !ok {
						continue
					}
					limit := !restricted && harmlessLimits[p.name] != ""
					if limit {
						limited++
					}
					cells++
					t.Run(fmt.Sprintf("%s/%s/%s/%s", kind, tx.name, p.name, fname), func(t *testing.T) {
						ids, unmatched, ok := classify([]byte(text))
						require.True(t, ok)
						assert.Contains(t, ids, tx.l.id)
						switch {
						case limit:
							assert.NotEmpty(t, unmatched, "documented limit: %s", harmlessLimits[p.name])
						case restricted:
							assert.True(t, slices.ContainsFunc(unmatched, func(u string) bool {
								return strings.Contains(u, "non-commercial use only")
							}), "%q", unmatched)
						default:
							assert.Empty(t, unmatched)
						}
					})
				}
			}
		}
	}
	t.Logf("matrix: %d cells, %d of them harmless cells flagged as documented limits", cells, limited)
}

// Standard BSD-3-Clause texts name "the copyright holder" in the name slot.
// That wording is not a copyright statement, so it must not be flagged.
func TestNameSlotCopyrightHolder(t *testing.T) {
	base := readTestdata(t, "bsd-3-clause.txt")
	for _, name := range []string{
		"the copyright holder nor the names of its contributors",
		"the copyright holders nor the names of any contributors",
		"the names of the copyright holders nor the names of any contributors",
		"the copyright owner nor the names of its contributors",
	} {
		t.Run(name, func(t *testing.T) {
			text := strings.Replace(base, "the name of Google LLC nor the names of its\ncontributors", name, 1)
			require.NotEqual(t, base, text)
			ids, unmatched, ok := classify([]byte(text))
			require.True(t, ok)
			assert.Contains(t, ids, "BSD-3-Clause")
			assert.Empty(t, unmatched)
		})
	}
}
