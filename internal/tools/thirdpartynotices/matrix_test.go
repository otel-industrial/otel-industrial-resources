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

func TestCopyrightMatrix(t *testing.T) {
	texts := matrixTexts(t)
	cells := 0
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
					cells++
					t.Run(fmt.Sprintf("%s/%s/%s/%s", kind, tx.name, p.name, fname), func(t *testing.T) {
						ids, unmatched, ok := classify([]byte(text))
						require.True(t, ok)
						assert.Contains(t, ids, tx.l.id)
						if restricted {
							assert.True(t, slices.ContainsFunc(unmatched, func(u string) bool {
								return strings.Contains(u, "non-commercial use only")
							}), "%q", unmatched)
						} else {
							assert.Empty(t, unmatched)
						}
					})
				}
			}
		}
	}
	t.Logf("matrix: %d cells", cells)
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

// The terms probe matrix: edits to a standard license text that add terms,
// which must fail, and edits that add none, which must pass. Each cell names
// the fixture, the edit and, for a failing cell, text the reported unmatched
// text must contain.

type termsProbe struct {
	name, file, id string
	old, new       string // replace the first old with new; old "" prepends, old "$" appends
	fails          string // "" if the cell must pass
}

func (p termsProbe) text(t *testing.T) string {
	t.Helper()
	base := readTestdata(t, p.file)
	switch p.old {
	case "":
		return p.new + base
	case "$":
		return base + p.new
	}
	require.Contains(t, base, p.old, "fixture %s", p.file)
	return strings.Replace(base, p.old, p.new, 1)
}

const (
	mitTitle   = "\nThe MIT License (MIT)\n\n"
	mitHolders = "Copyright (c) 2023 Mochi-MQTT Organisation\nCopyright (c) 2019, 2022, 2023 Jonathan Blake (mochi-co)\n"
	bsd3Holder = "Copyright 2009 The Go Authors.\n"
	iscHolder  = "Copyright (c) 2012-2016 Dave Collins <dave@davec.name>\n"
	apacheSlot = "Copyright [yyyy] [name of copyright owner]"
)

// copyrightPlacements put a copyright line where each license has one:
// before MIT's grant, after MIT, before BSD-3-Clause, in ISC's copyright
// slot after its title, and in the slot of Apache-2.0's appendix.
func copyrightPlacements(line string) []termsProbe {
	return []termsProbe{
		{name: "mit-before", file: "mit.txt", id: "MIT", old: mitHolders, new: line + "\n"},
		{name: "mit-after", file: "mit.txt", id: "MIT", old: "$", new: "\n" + line + "\n"},
		{name: "bsd3-before", file: "bsd-3-clause.txt", id: "BSD-3-Clause", old: bsd3Holder, new: line + "\n"},
		{name: "isc-slot", file: "isc.txt", id: "ISC", old: iscHolder, new: line + "\n"},
		{name: "apache-appendix", file: "apache-2.0.txt", id: "Apache-2.0", old: apacheSlot, new: line},
	}
}

func termsProbes() []termsProbe {
	var probes []termsProbe

	// Gap 1: terms in a wildcard slot in the middle of a license pattern,
	// which licensecheck counts as matched.
	probes = append(probes,
		termsProbe{name: "slot/mit-object", file: "mit.txt", id: "MIT",
			old: "of this software and associated", new: "of this software for non-commercial purposes only and associated",
			fails: "non-commercial purposes only"},
		termsProbe{name: "slot/mit-liable-party", file: "mit.txt", id: "MIT",
			old: "SHALL THE\nAUTHORS OR COPYRIGHT HOLDERS BE LIABLE", new: "SHALL ACME (noncommercial use only) BE LIABLE",
			fails: "noncommercial use only"},
		termsProbe{name: "slot/bsd3-name-clause", file: "bsd-3-clause.txt", id: "BSD-3-Clause",
			old:   "Neither the name of Google LLC nor the names of its\ncontributors may be used",
			new:   "Neither this software nor any derivative may be sold or used for any commercial purpose without a paid license from Acme, nor may the name of Acme be used",
			fails: "commercial purpose"},
		termsProbe{name: "slot/bsd3-name-after-holder", file: "bsd-3-clause.txt", id: "BSD-3-Clause",
			old: "the name of Google LLC nor", new: "the name of the copyright holder, no commercial use allowed, nor",
			fails: "no commercial use allowed"},
		termsProbe{name: "slot/bsd3-list-marker", file: "bsd-3-clause.txt", id: "BSD-3-Clause",
			old: "   * Neither", new: "   Noncommercially Neither",
			fails: "Noncommercially"},
		termsProbe{name: "slot/bsd3-provided-by", file: "bsd-3-clause.txt", id: "BSD-3-Clause",
			old: "PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS", new: "PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS, for evaluation only,",
			fails: "for evaluation only"},
		termsProbe{name: "slot/bsd3-permission-from", file: "bsd-3-clause.txt", id: "BSD-3-Clause",
			old: "prior written permission.", new: "prior written permission from Acme, required for commercial use.",
			fails: "required for commercial use"},
		termsProbe{name: "slot/bsd2-liable-party", file: "bsd-2-clause.txt", id: "BSD-2-Clause",
			old: "SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE", new: "SHALL THE COPYRIGHT HOLDER, for personal use only, BE LIABLE",
			fails: "for personal use only"},
		termsProbe{name: "slot/isc-disclaimer-party", file: "isc.txt", id: "ISC",
			old: "THE AUTHOR DISCLAIMS", new: "THE AUTHOR (personal use only) DISCLAIMS",
			fails: "personal use only"},
		termsProbe{name: "slot/apache-object", file: "apache-2.0.txt", id: "Apache-2.0",
			old: "you may not use this file except", new: "you may not use this file for commercial purposes except",
			fails: "for commercial purposes"},
	)

	// Gap 2: terms on a copyright line that a word list would miss.
	for _, line := range []struct{ text, fails string }{
		{"Copyright (c) 2024 Acme Inc. Proprietary and confidential.", "Proprietary and confidential"},
		{"Copyright (c) 2024 Acme Inc. Free for personal projects; businesses need to purchase a seat.", "personal projects"},
		{"Copyright 2024 Acme. Cannot be sold or deployed in production without a paid subscription.", "paid subscription"},
	} {
		for _, p := range copyrightPlacements(line.text) {
			p.name = "copyright-terms/" + p.name + "/" + line.text
			p.fails = line.fails
			probes = append(probes, p)
		}
	}

	// Gap 3: terms in brackets, after a hyphenated word, or after an
	// address or a dash, on a copyright line.
	for _, line := range []struct{ text, fails string }{
		{"Copyright (c) 2024 Acme [for non-commercial use only]", "for non-commercial use only"},
		{"Copyright (c) 2024 Acme {for non-commercial use only}", "for non-commercial use only"},
		{"Copyright (c) 2024 Acme <for non-commercial use only>", "for non-commercial use only"},
		{"Copyright 2024 Acme <non-commercial use only, contact sales@acme.example>", "non-commercial use only"},
		{"Copyright 2024 Acme <non-commercial use only, see https://acme.example>", "non-commercial use only"},
		{"Copyright 2024 Acme <evaluation only. Ask Acme>", "evaluation only"},
		{"Copyright 2024 Acme, non-commercial use", "non-commercial use"},
		{"Copyright 2024 Acme non-commercial evaluation-only", "evaluation-only"},
		{"Copyright 2024 Acme, non-commercial, evaluation", "evaluation"},
		{"Copyright 2024 Acme <legal@acme.example>. Personal use.", "Personal use"},
		{"Copyright 2024 Acme <legal@acme.example>. Proprietary and confidential.", "Proprietary and confidential"},
		{"Copyright 2024 Acme https://acme.example/. Proprietary and confidential.", "Proprietary and confidential"},
		{"Copyright (c) 2024 Acme Inc. - Proprietary and confidential", "Proprietary and confidential"},
		{"Copyright (c) Acme Inc. 2024 Proprietary and confidential", "Proprietary and confidential"},
	} {
		for _, p := range copyrightPlacements(line.text) {
			p.name = "copyright-brackets/" + p.name + "/" + line.text
			p.fails = line.fails
			probes = append(probes, p)
		}
	}

	// Terms in angle brackets, which licensecheck skips as an HTML tag.
	probes = append(probes,
		termsProbe{name: "tag/mit-object", file: "mit.txt", id: "MIT",
			old: "of this software and associated", new: "of this software <for evaluation only> and associated",
			fails: "for evaluation only"},
		termsProbe{name: "tag/mit-real-tag-name", file: "mit.txt", id: "MIT",
			old: "of this software and associated", new: "of this software <a for evaluation only> and associated",
			fails: "for evaluation only"},
		termsProbe{name: "tag/mit-after", file: "mit.txt", id: "MIT",
			old: "$", new: "\n<for non-commercial use only>\n",
			fails: "for non-commercial use only"},
		termsProbe{name: "tag/mit-html", file: "mit.txt", id: "MIT",
			old: "of this software and associated", new: "of <b>this software</b> and<br/> <a href=\"#files\">associated</a>"},
	)

	// Template fields, addresses and user names are not terms.
	for _, line := range []string{
		"Copyright (c) [year] [fullname]",
		"Copyright (c) <year> <copyright holders>",
		"Copyright {yyyy} {name of copyright owner}",
		"Copyright (c) 2024 Some One <someone at acme dot example>",
		"Copyright (c) 2024 Some One <https://acme.example/someone>",
		"Copyright (c) 2024 Some One <one@acme.example>, Else One <else@acme.example>.",
		"Copyright (c) 2024 Some One (some-one)",
		"Copyright (c) 2024 some-one",
		"Copyright (c) 2024 Acme Inc. <legal@acme.example>. All rights reserved.",
	} {
		for _, p := range copyrightPlacements(line) {
			p.name = "copyright-fields/" + p.name + "/" + line
			probes = append(probes, p)
		}
	}

	// Lines a word list rejected that state no terms.
	for _, line := range []string{
		"Copyright (c) 2014 Brian May",
		"Copyright (c) May 2015 Acme",
		"Copyright (c) 2015 Acme Inc. All rights reserved.",
		"Modified work Copyright 2016 Acme",
		"Original work Copyright 2014 Brian May",
		"Copyright (c) 2020, Oracle and/or its affiliates.",
		"Copyright (c) 2016 the go-yaml Project Contributors",
	} {
		for _, p := range copyrightPlacements(line) {
			p.name = "copyright-plain/" + p.name + "/" + line
			probes = append(probes, p)
		}
	}

	// Titles and SPDX identifier lines.
	probes = append(probes,
		termsProbe{name: "title/new-bsd", file: "bsd-3-clause.txt", id: "BSD-3-Clause", old: "", new: "New BSD License\n\n"},
		termsProbe{name: "title/modified-bsd", file: "bsd-3-clause.txt", id: "BSD-3-Clause", old: "", new: "Modified BSD License\n\n"},
		termsProbe{name: "title/bsd-3-clause-new-or-revised", file: "bsd-3-clause.txt", id: "BSD-3-Clause", old: "", new: "BSD 3-Clause \"New\" or \"Revised\" License\n\n"},
		termsProbe{name: "title/simplified-bsd", file: "bsd-2-clause.txt", id: "BSD-2-Clause", old: "", new: "Simplified BSD License\n\n"},
		termsProbe{name: "title/bsd", file: "bsd-2-clause.txt", id: "BSD-2-Clause", old: "", new: "BSD License\n\n"},
		termsProbe{name: "spdx/mit-before", file: "mit.txt", id: "MIT", old: mitTitle, new: "SPDX-License-Identifier: MIT\n\n"},
		termsProbe{name: "spdx/mit-after", file: "mit.txt", id: "MIT", old: "$", new: "\nSPDX-License-Identifier: MIT\n"},
		// An identifier for a license the file does not hold is not a title.
		termsProbe{name: "spdx/other-license", file: "mit.txt", id: "MIT", old: "$", new: "\nSPDX-License-Identifier: BUSL-1.1\n", fails: "BUSL-1.1"},
	)

	// What real dependencies put in the slots, which must pass.
	probes = append(probes,
		termsProbe{name: "real/bsd3-name-copyright-holder", file: "bsd-3-clause.txt", id: "BSD-3-Clause",
			old: "the name of Google LLC nor the names of its\ncontributors", new: "the name of the copyright holder nor the names of its\ncontributors"},
		termsProbe{name: "real/bsd3-my-name", file: "bsd-3-clause.txt", id: "BSD-3-Clause",
			old: "Neither the name of Google LLC nor the names of its\ncontributors may be", new: "My name, Ulrich Kunitz, may not be"},
		termsProbe{name: "real/bsd3-two-names", file: "bsd-3-clause.txt", id: "BSD-3-Clause",
			old: "the name of Google LLC nor", new: "the name of Facebook, nor Meta, nor"},
		termsProbe{name: "real/bsd3-numbered", file: "bsd-3-clause.txt", id: "BSD-3-Clause",
			old: "   * Neither", new: "   3. Neither"},
		termsProbe{name: "real/bsd3-liable-company", file: "bsd-3-clause.txt", id: "BSD-3-Clause",
			old: "SHALL THE COPYRIGHT\nOWNER OR CONTRIBUTORS", new: "SHALL INTEL CORPORATION OR\nCONTRIBUTORS"},
		termsProbe{name: "real/isc-two-statements", file: "isc.txt", id: "ISC",
			old: iscHolder, new: "Copyright (c) 2013-2017 The btcsuite developers\nCopyright (c) 2015-2024 The Decred developers\n"},
		termsProbe{name: "real/apache-appendix-holder", file: "apache-2.0.txt", id: "Apache-2.0",
			old: apacheSlot, new: "Copyright 2016-present Datadog, Inc."},
		termsProbe{name: "real/apache-this-product", file: "apache-2.0.txt", id: "Apache-2.0",
			old: "use this file except", new: "use this product except"},
	)
	return probes
}

func TestTermsProbeMatrix(t *testing.T) {
	for _, p := range termsProbes() {
		t.Run(p.name, func(t *testing.T) {
			ids, unmatched, ok := classify([]byte(p.text(t)))
			require.True(t, ok)
			assert.Contains(t, ids, p.id)
			if p.fails == "" {
				assert.Empty(t, unmatched)
				return
			}
			assert.True(t, slices.ContainsFunc(unmatched, func(u string) bool {
				return strings.Contains(u, p.fails)
			}), "want unmatched text with %q, got %q", p.fails, unmatched)
		})
	}
}
