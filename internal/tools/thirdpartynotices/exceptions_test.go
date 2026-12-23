package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testExceptions stand in for the real ones in allowlist.go, so the tests do
// not depend on which modules the distributions link.
var testExceptions = []exception{
	{Module: "github.com/Hashi/lru", Licenses: []string{"MPL-2.0"}},
	{Module: "example.com/localmpl", Licenses: []string{"MPL-2.0"}},
}

func readTestdata(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return string(b)
}

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// problemsFor returns the problems that name key.
func problemsFor(problems []string, key string) []string {
	var out []string
	for _, p := range problems {
		if strings.HasPrefix(p, key+": ") {
			out = append(out, p)
		}
	}
	return out
}

func TestMPLNeedsAnException(t *testing.T) {
	dir := mkfiles(t, t.TempDir(), map[string]string{"LICENSE": "@mpl-2.0.txt"})
	pkgs := []pkg{lib("example.com/mpl", "v1.0.0", dir, "")}

	_, problems := collect(pkgs, firstParty, nil)
	assert.Equal(t, []string{"example.com/mpl@v1.0.0: LICENSE: MPL-2.0 is not on the license allow-list"}, problems)

	_, problems = collect(pkgs, firstParty, []exception{{Module: "example.com/mpl", Licenses: []string{"MPL-2.0"}}})
	assert.Empty(t, problems)

	// An exception for one module allows nothing for another.
	_, problems = collect(pkgs, firstParty, []exception{{Module: "example.com/other", Licenses: []string{"MPL-2.0"}}})
	assert.Len(t, problems, 1)
}

// A license file with text that changes its terms fails even when
// licensecheck matches most of it.
func TestUnmatchedText(t *testing.T) {
	apache := readTestdata(t, "apache-2.0.txt")
	mit := readTestdata(t, "mit.txt")
	root := t.TempDir()
	cc := mkfiles(t, filepath.Join(root, "cc"), map[string]string{"LICENSE": apache + readTestdata(t, "commons-clause.txt")})
	nc := mkfiles(t, filepath.Join(root, "nc"), map[string]string{"LICENSE": mit + readTestdata(t, "noncommercial.txt")})
	// Titles, separators and copyright lines are not terms.
	titled := mkfiles(t, filepath.Join(root, "titled"), map[string]string{
		"LICENSE": "The MIT License (MIT)\n=====================\n\nCopyright (c) 2020 Someone <a@b.example>\nCopyright 2021 Someone Else. All rights reserved.\n\n" + strings.TrimSpace(mit) + "\n",
	})
	pkgs := []pkg{
		lib("example.com/cc", "v1.0.0", cc, ""),
		lib("example.com/nc", "v1.0.0", nc, ""),
		lib("example.com/titled", "v1.0.0", titled, ""),
	}
	_, problems := collect(pkgs, firstParty, nil)
	assert.NotEmpty(t, problemsFor(problems, "example.com/cc@v1.0.0"), "Commons Clause appended to Apache-2.0")
	assert.NotEmpty(t, problemsFor(problems, "example.com/nc@v1.0.0"), "non-commercial clause appended to MIT")
	assert.Empty(t, problemsFor(problems, "example.com/titled@v1.0.0"))
}

// Extra text that a person reviewed is allowed for that exact file content.
func TestReviewedText(t *testing.T) {
	content := readTestdata(t, "mit.txt") + "\nFiles: internal/foo/*\n"
	dir := mkfiles(t, t.TempDir(), map[string]string{"LICENSE": content})
	pkgs := []pkg{lib("example.com/composite", "v1.0.0", dir, "")}

	_, problems := collect(pkgs, firstParty, nil)
	require.Len(t, problems, 1)
	assert.Contains(t, problems[0], `example.com/composite@v1.0.0: LICENSE: text beyond the license and copyright lines needs review: "Files: internal/foo/*"`)

	reviewed := []exception{{Module: "example.com/composite", ReviewedText: map[string]string{"LICENSE": sha(content)}}}
	_, problems = collect(pkgs, firstParty, reviewed)
	assert.Empty(t, problems)

	// A changed file needs a new review.
	stale := []exception{{Module: "example.com/composite", ReviewedText: map[string]string{"LICENSE": sha(content + "x")}}}
	_, problems = collect(pkgs, firstParty, stale)
	assert.Len(t, problems, 1)
}

func TestLicensesDirectory(t *testing.T) {
	dir := mkfiles(t, t.TempDir(), map[string]string{
		"LICENSE":                 "@mit.txt",
		"LICENSES.txt":            "@bsd-3-clause.txt",
		"LICENSES/Apache-2.0.txt": "@apache-2.0.txt",
		"sub/sub.go":              "package sub",
		"sub/LICENSES/MIT.txt":    "@mit.txt",
		"unlinked/LICENSES/x.txt": "@unlicense.txt",
	})
	pkgs := []pkg{lib("example.com/reuse", "v1.0.0", dir, "sub")}
	entries, problems := collect(pkgs, firstParty, nil)
	assert.Empty(t, problems)
	require.Len(t, entries, 1)
	assert.Equal(t, []string{"LICENSE", "LICENSES.txt", "LICENSES/Apache-2.0.txt", "sub/LICENSES/MIT.txt"}, entries[0].Files)
	assert.Equal(t, []string{"Apache-2.0", "BSD-3-Clause", "MIT"}, entries[0].Licenses)
}

const eplHeader = `// Copyright (c) 2012-2022 Example Solutions and others
//
// This program and the accompanying materials are made available under the
// terms of the Eclipse Public License 2.0 which is available at
// http://www.eclipse.org/legal/epl-2.0.
//
// SPDX-License-Identifier: EPL-2.0
`

const apacheHeader = `// Copyright (c) Example Water Company, LLC
// SPDX-License-Identifier: Apache-2.0
//
`

func sparkException() exception {
	return exception{
		Module:        "example.com/spark",
		Version:       "v0.0.0-20260526170218-8540b400c6d8",
		NoLicenseFile: true,
		Licenses:      []string{"EPL-2.0", "Apache-2.0"},
		Headers:       []string{"proto/p.pb.go", "topic.go"},
		Texts:         []string{"EPL-2.0", "Apache-2.0"},
		Note:          "No license file. Only the files above carry license headers.\n",
	}
}

func sparkModule(t *testing.T) string {
	return mkfiles(t, t.TempDir(), map[string]string{
		"proto/p.pb.go": eplHeader + "\n// Payload definition\n\npackage proto\n",
		"topic.go":      apacheHeader + "//go:generate stringer -type=MessageType\n\npackage spark\n",
		"recv/r.go":     "package recv\n",
	})
}

func TestExceptionWithoutLicenseFile(t *testing.T) {
	dir := sparkModule(t)
	pkgs := []pkg{
		lib("example.com/spark", "v0.0.0-20260526170218-8540b400c6d8", dir, ""),
		lib("example.com/spark", "v0.0.0-20260526170218-8540b400c6d8", dir, "proto"),
		lib("example.com/spark", "v0.0.0-20260526170218-8540b400c6d8", dir, "recv"),
	}
	entries, problems := collect(pkgs, firstParty, []exception{sparkException()})
	assert.Empty(t, problems)
	require.Len(t, entries, 1)
	e := entries[0]
	assert.Empty(t, e.Files)
	assert.Equal(t, []string{"Apache-2.0", "EPL-2.0"}, e.Licenses)
	assert.Equal(t, "https://proxy.golang.org/example.com/spark/@v/v0.0.0-20260526170218-8540b400c6d8.zip", e.Source)

	epl, err := os.ReadFile(filepath.Join("texts", "EPL-2.0.txt"))
	require.NoError(t, err)
	apache, err := os.ReadFile(filepath.Join("texts", "Apache-2.0.txt"))
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{
		"proto/p.pb.go.license-header": []byte(eplHeader),
		"topic.go.license-header":      []byte("// Copyright (c) Example Water Company, LLC\n// SPDX-License-Identifier: Apache-2.0\n//\n"),
		"LICENSE.EPL-2.0.txt":          epl,
		"LICENSE.Apache-2.0.txt":       apache,
		"NOTE.txt":                     []byte("No license file. Only the files above carry license headers.\n"),
	}, e.Generated)

	out := filepath.Join(t.TempDir(), "out")
	require.NoError(t, write(out, "test", entries))
	got, err := os.ReadFile(filepath.Join(out, "example.com", "spark@v0.0.0-20260526170218-8540b400c6d8", "proto", "p.pb.go.license-header"))
	require.NoError(t, err)
	assert.Equal(t, eplHeader, string(got))
	assert.FileExists(t, filepath.Join(out, "example.com", "spark@v0.0.0-20260526170218-8540b400c6d8", "NOTE.txt"))
}

// EPL-2.0 is allowed only for the module the exception names.
func TestExceptionLicenseIsPerModule(t *testing.T) {
	dir := mkfiles(t, t.TempDir(), map[string]string{"LICENSE": "@../texts/EPL-2.0.txt"})
	pkgs := []pkg{lib("example.com/other", "v1.0.0", dir, "")}
	_, problems := collect(pkgs, firstParty, []exception{sparkException()})
	assert.Equal(t, []string{"example.com/other@v1.0.0: LICENSE: EPL-2.0 is not on the license allow-list"}, problems)
}

// A header named by an exception must exist and start with a comment.
func TestExceptionHeaderMissing(t *testing.T) {
	dir := sparkModule(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topic.go"), []byte("package spark\n"), 0o644))
	pkgs := []pkg{lib("example.com/spark", "v0.0.0-20260526170218-8540b400c6d8", dir, "")}
	_, problems := collect(pkgs, firstParty, []exception{sparkException()})
	assert.Equal(t, []string{"example.com/spark@v0.0.0-20260526170218-8540b400c6d8: topic.go: no license header"}, problems)
}

// The packages linked depend on GOOS and build tags, as for the build.
func TestListPackagesFollowsGOOSAndTags(t *testing.T) {
	root := t.TempDir()
	mkfiles(t, root, map[string]string{
		"main/go.mod":          "module example.com/main\n\ngo 1.21\n\nrequire example.com/dep v1.0.0\n\nreplace example.com/dep => ../dep\n",
		"main/main.go":         "package main\n\nfunc main() {}\n",
		"main/os_linux.go":     "package main\n\nimport _ \"example.com/dep/linuxonly\"\n",
		"main/os_windows.go":   "package main\n\nimport _ \"example.com/dep/windowsonly\"\n",
		"main/tagged.go":       "//go:build extra\n\npackage main\n\nimport _ \"example.com/dep/tagged\"\n",
		"dep/go.mod":           "module example.com/dep\n\ngo 1.21\n",
		"dep/linuxonly/l.go":   "package linuxonly\n",
		"dep/windowsonly/w.go": "package windowsonly\n",
		"dep/tagged/t.go":      "package tagged\n",
	})
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("CGO_ENABLED", "0")

	paths := func(goos, tags string) []string {
		t.Setenv("GOOS", goos)
		pkgs, err := listPackages(filepath.Join(root, "main"), tags)
		require.NoError(t, err)
		var out []string
		for _, p := range pkgs {
			if strings.HasPrefix(p.ImportPath, "example.com/dep/") {
				out = append(out, p.ImportPath)
			}
		}
		return out
	}
	assert.Equal(t, []string{"example.com/dep/linuxonly"}, paths("linux", ""))
	assert.Equal(t, []string{"example.com/dep/windowsonly"}, paths("windows", ""))
	assert.ElementsMatch(t, []string{"example.com/dep/linuxonly", "example.com/dep/tagged"}, paths("linux", "extra"))
}

// -tags reaches go list: a module that only a tagged file imports is checked
// only with the tag.
func TestRunTags(t *testing.T) {
	root := t.TempDir()
	mkfiles(t, root, map[string]string{
		"main/go.mod":    "module example.com/main\n\ngo 1.21\n\nrequire example.com/tagdep v1.0.0\n\nreplace example.com/tagdep => ../tagdep\n",
		"main/main.go":   "package main\n\nfunc main() {}\n",
		"main/tagged.go": "//go:build extra\n\npackage main\n\nimport _ \"example.com/tagdep\"\n",
		"tagdep/go.mod":  "module example.com/tagdep\n\ngo 1.21\n",
		"tagdep/t.go":    "package tagdep\n",
	})
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")

	var stdout, stderr strings.Builder
	assert.Equal(t, 0, run([]string{"-dir", filepath.Join(root, "main")}, &stdout, &stderr), stderr.String())
	stderr.Reset()
	assert.Equal(t, 1, run([]string{"-dir", filepath.Join(root, "main"), "-tags", "extra"}, &stdout, &stderr))
	assert.Contains(t, stderr.String(), "example.com/tagdep@local: no license file for package example.com/tagdep")
}

// The real exceptions allow MPL-2.0 for golang-lru/v2, under the CNCF
// exception for github.com/hashicorp/golang-lru, and for no unrelated module.
func TestGolangLRUv2Exception(t *testing.T) {
	dir := mkfiles(t, t.TempDir(), map[string]string{"LICENSE": "@mpl-2.0.txt"})

	_, problems := collect([]pkg{lib("github.com/hashicorp/golang-lru/v2", "v2.0.7", dir, "")}, firstParty, exceptions)
	assert.Empty(t, problems)

	_, problems = collect([]pkg{lib("github.com/hashicorp/unrelated", "v1.0.0", dir, "")}, firstParty, exceptions)
	assert.Equal(t, []string{"github.com/hashicorp/unrelated@v1.0.0: LICENSE: MPL-2.0 is not on the license allow-list"}, problems)
}

// A line that starts like a copyright line but carries terms is not a
// copyright line. Each line follows an MIT license, where licensecheck leaves
// it unmatched. (Before the license, MIT's copyright slot absorbs it: see the
// gate's limits in docs/release.md.)
func TestCopyrightLines(t *testing.T) {
	mit := readTestdata(t, "mit.txt")
	restricted := []string{
		"Commercial use of this software is prohibited. All rights reserved.",
		"Copyright holders forbid any commercial use of the Software.",
		"(c) No commercial use permitted.",
		"Copyright 2020 Foo. Licensed for non-commercial use only.",
	}
	for _, line := range restricted {
		t.Run(line, func(t *testing.T) {
			dir := mkfiles(t, t.TempDir(), map[string]string{"LICENSE": mit + "\n" + line + "\n"})
			_, problems := collect([]pkg{lib("example.com/r", "v1.0.0", dir, "")}, firstParty, nil)
			require.Len(t, problems, 1)
			assert.Contains(t, problems[0], "needs review: "+strconv.Quote(line))
		})
	}

	// Before the license, where MIT's and BSD-3-Clause's copyright slots
	// match it, a copyright line with terms still fails.
	bsd := readTestdata(t, "bsd-3-clause.txt")
	slotted := append(restricted[1:],
		"COPYRIGHT 2024 ACME. FOR NON-COMMERCIAL USE ONLY.",
		"copyright 2024 acme, for non-commercial use only",
		"COPYRIGHT ACME. NO COMMERCIAL USE.",
	)
	for _, line := range slotted {
		for name, license := range map[string]string{"mit": strings.TrimPrefix(mit, "The MIT License (MIT)\n"), "bsd": bsd} {
			t.Run("slot/"+name+"/"+line, func(t *testing.T) {
				dir := mkfiles(t, t.TempDir(), map[string]string{"LICENSE": line + "\n\n" + license})
				_, problems := collect([]pkg{lib("example.com/r", "v1.0.0", dir, "")}, firstParty, nil)
				require.Len(t, problems, 1)
				assert.Contains(t, problems[0], "needs review: "+strconv.Quote(line))
			})
		}
	}

	plain := []string{
		"Copyright (c) 2009 The Go Authors. All rights reserved.",
		"Copyright 2015-2020 Foo Bar <foo@bar.example>, https://foo.example/",
		"Copyright © 2021 Baz Qux",
		"(c) 2011-2016 Some One",
		"Copyright (C) 2006-2010 Kirill Simonov",
		"All Rights Reserved.",
	}
	for _, line := range plain {
		t.Run(line, func(t *testing.T) {
			dir := mkfiles(t, t.TempDir(), map[string]string{"LICENSE": mit + "\n" + line + "\n"})
			_, problems := collect([]pkg{lib("example.com/p", "v1.0.0", dir, "")}, firstParty, nil)
			assert.Empty(t, problems)
		})
	}
}

// NOTICE, PATENTS, COPYRIGHT, EULA and TERMS files are copied. They may hold
// only allowed licenses, copyright lines and known attribution text, or
// reviewed content.
func TestNoticeTerms(t *testing.T) {
	root := t.TempDir()
	ok := mkfiles(t, filepath.Join(root, "ok"), map[string]string{
		"LICENSE":       "@mit.txt",
		"NOTICE":        "This product includes software developed at Example (https://example.com/).\n\n" + readTestdata(t, "bsd-3-clause.txt"),
		"COPYRIGHT":     "Copyright 2020 Example Authors\n",
		"EULA.md":       "See the LICENSE file.\n",
		"TERMS":         "See LICENSE.\n",
		"copyright.go":  "package ok\n",
		"terms_test.go": "package ok\n",
	})
	bad := map[string]string{
		"NOTICE":    "This software is not for commercial use.\n",
		"COPYRIGHT": "Copyright 2020 Example. Commercial use is prohibited.\n",
		"EULA":      "Licensed for evaluation only.\n",
		"TERMS.txt": "The Software may not be used in production.\n",
		"PATENTS":   "No patent rights for any field of use other than research.\n",
	}
	pkgs := []pkg{lib("example.com/ok", "v1.0.0", ok, "")}
	for name, text := range bad {
		dir := mkfiles(t, filepath.Join(root, "bad", name), map[string]string{"LICENSE": "@mit.txt", name: text})
		pkgs = append(pkgs, lib("example.com/bad/"+name, "v1.0.0", dir, ""))
	}
	entries, problems := collect(pkgs, firstParty, nil)
	var okEntry *entry
	for _, e := range entries {
		if e.Path == "example.com/ok" {
			okEntry = e
		}
	}
	require.NotNil(t, okEntry)
	assert.Equal(t, []string{"COPYRIGHT", "EULA.md", "LICENSE", "NOTICE", "TERMS"}, okEntry.Files)
	assert.Empty(t, problemsFor(problems, "example.com/ok@v1.0.0"))
	for name, text := range bad {
		key := "example.com/bad/" + name + "@v1.0.0"
		got := problemsFor(problems, key)
		if assert.Len(t, got, 1, name) {
			assert.Equal(t, key+": "+name+": text beyond licenses, copyright lines and attributions needs review: "+strconv.Quote(strings.TrimSpace(text)), got[0])
		}
	}

	// A reviewed notice file passes, for its exact content only.
	dir := mkfiles(t, filepath.Join(root, "reviewed"), map[string]string{"LICENSE": "@mit.txt", "NOTICE": bad["NOTICE"]})
	p := []pkg{lib("example.com/reviewed", "v1.0.0", dir, "")}
	_, problems = collect(p, firstParty, []exception{{Module: "example.com/reviewed", ReviewedText: map[string]string{"NOTICE": sha(bad["NOTICE"])}}})
	assert.Empty(t, problems)
}

// Attribution text real notice files hold passes. Any other text needs
// review, whatever words it uses, and so does a license outside the
// allow-list.
func TestNoticeText(t *testing.T) {
	const header = "Acme Widget\nCopyright 2020 Acme, Inc.\n\n"
	apache := `Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
`
	pass := map[string]string{
		"title and copyright": header,
		"developed at":        header + "This product includes software developed at\nSoundCloud Ltd. (http://soundcloud.com/).\n",
		"developed by":        header + "This product includes software developed by The Apache Software\nFoundation (http://www.apache.org/).\n",
		"apache header":       "Copyright 2014 gRPC authors.\n\n" + apache,
		"mit text":            header + readTestdata(t, "mit.txt"),
		"licensed under":      "Copyright (c) Acme Corporation. All rights reserved.\nLicensed under the MIT License.\n",
		"go style":            "Copyright 2009 The Go Authors. All rights reserved. Use of this source code\nis governed by a BSD-style license that can be found in the LICENSE file.\n",
	}
	for name, text := range pass {
		t.Run("pass/"+name, func(t *testing.T) {
			assert.Empty(t, noticeProblem(t, text))
		})
	}
	fail := map[string]string{
		"issue 103 example":    "Free for personal projects; businesses need to purchase a seat.",
		"seat":                 "Companies with more than ten employees must buy a subscription.",
		"named":                "Personal Use",
		"capitals":             "FOR EVALUATION ONLY",
		"attribution and more": "This product includes software developed at Acme (http://acme.example/), free for hobbyists.",
		"after attribution":    "This product includes software developed at Acme (http://acme.example/). Hobbyists only.",
		"attribution holder":   "This product includes software developed by Acme for hobbyists only.",
		"on copyright line":    "Copyright 2020 Acme. Hobbyists only, please.",
		"known restriction":    "This software is not for commercial use.",
	}
	for name, text := range fail {
		for where, whole := range map[string]string{
			"alone":  text + "\n",
			"after":  header + text + "\n",
			"joined": strings.TrimSpace(header) + "\n" + text + "\n",
			"apache": "Copyright 2020 Acme, Inc.\n\n" + apache + "\n" + text + "\n",
			"mit":    readTestdata(t, "mit.txt") + "\n" + text + "\n",
		} {
			if where == "alone" && name == "named" {
				continue // reads as the name of the project
			}
			t.Run("fail/"+name+"/"+where, func(t *testing.T) {
				assert.NotEmpty(t, noticeProblem(t, whole))
			})
		}
	}
	t.Run("license off the allow-list", func(t *testing.T) {
		text := header + readTestdata(t, "unlicense.txt")
		assert.Contains(t, noticeProblem(t, text), "Unlicense")
		assert.Empty(t, noticeProblem(t, text, "Unlicense"))
	})
	t.Run("terms in a license", func(t *testing.T) {
		text := strings.Replace(readTestdata(t, "mit.txt"), "of this software and associated", "of this software for hobby purposes only and associated", 1)
		assert.Contains(t, noticeProblem(t, header+text), "for hobby purposes only")
	})
}

// A reviewed notice file passes in any module, and a changed copy does not.
func TestReviewedNotices(t *testing.T) {
	// The NOTICE file of github.com/prometheus/client_model.
	text := `Data model artifacts for Prometheus.
Copyright 2012-2015 The Prometheus Authors

This product includes software developed at
SoundCloud Ltd. (http://soundcloud.com/).
`
	assert.Empty(t, noticeProblem(t, text))
	assert.NotEmpty(t, noticeProblem(t, text+"Pay us.\n"))
}

// noticeProblem returns what the gate reports for a module under MIT with
// text as its NOTICE file, or "". The module may use licenses.
func noticeProblem(t *testing.T, text string, licenses ...string) string {
	dir := mkfiles(t, t.TempDir(), map[string]string{"LICENSE": "@mit.txt", "NOTICE": text})
	var exceptions []exception
	if len(licenses) > 0 {
		exceptions = []exception{{Module: "example.com/a", Licenses: licenses}}
	}
	_, problems := collect([]pkg{lib("example.com/a", "v1.0.0", dir, "")}, firstParty, exceptions)
	return strings.Join(problems, "\n")
}

// The real Sparkplug exception covers its pinned version only.
func TestSparkplugExceptionIsPinned(t *testing.T) {
	const path = "github.com/jmacd/opentelemetry-mqtt-sparkplug"
	var ex *exception
	for i := range exceptions {
		if exceptions[i].Module == path {
			ex = &exceptions[i]
		}
	}
	require.NotNil(t, ex)
	require.NotEmpty(t, ex.Version)

	files := map[string]string{"sparkplug/receiver.go": "package sparkplug\n"}
	for _, h := range ex.Headers {
		files[h] = "// Copyright (c) Example\n// SPDX-License-Identifier: Apache-2.0\n\npackage x\n"
	}
	dir := mkfiles(t, t.TempDir(), files)
	pkgs := []pkg{lib(path, ex.Version, dir, "sparkplug")}
	_, problems := collect(pkgs, firstParty, exceptions)
	assert.Empty(t, problems)

	pkgs[0].Module.Version = "v0.0.0-20261126061520-1f98c4e16281"
	_, problems = collect(pkgs, firstParty, exceptions)
	assert.Equal(t, []string{path + "@v0.0.0-20261126061520-1f98c4e16281: no license file for package " + path + "/sparkplug"}, problems)
}

// write lists the files an exception generates, with their SHA-256, in
// generated.sha256, so the tarball check can verify them without knowing the
// exceptions.
func TestGeneratedManifest(t *testing.T) {
	dir := sparkModule(t)
	pkgs := []pkg{lib("example.com/spark", "v0.0.0-20260526170218-8540b400c6d8", dir, "")}
	entries, problems := collect(pkgs, firstParty, []exception{sparkException()})
	require.Empty(t, problems)
	out := filepath.Join(t.TempDir(), "out")
	require.NoError(t, write(out, "test", entries))

	var want strings.Builder
	key := "example.com/spark@v0.0.0-20260526170218-8540b400c6d8"
	for _, f := range []string{"LICENSE.Apache-2.0.txt", "LICENSE.EPL-2.0.txt", "NOTE.txt", "proto/p.pb.go.license-header", "topic.go.license-header"} {
		data, err := os.ReadFile(filepath.Join(out, key, filepath.FromSlash(f)))
		require.NoError(t, err)
		want.WriteString(sha(string(data)) + "  " + key + "/" + f + "\n")
	}
	got, err := os.ReadFile(filepath.Join(out, "generated.sha256"))
	require.NoError(t, err)
	assert.Equal(t, want.String(), string(got))
}

// -generated prints that manifest from the source, without writing notices.
func TestRunGenerated(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	root := t.TempDir()
	mkfiles(t, root, map[string]string{
		"main/go.mod":  "module example.com/main\n\ngo 1.21\n\nrequire example.com/dep v1.0.0\n\nreplace example.com/dep => ../dep\n",
		"main/main.go": "package main\n\nimport _ \"example.com/dep\"\n\nfunc main() {}\n",
		"dep/go.mod":   "module example.com/dep\n\ngo 1.21\n",
		"dep/d.go":     "package dep\n",
	})
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	saved := exceptions
	t.Cleanup(func() { exceptions = saved })
	exceptions = []exception{{Module: "example.com/dep", NoLicenseFile: true, Licenses: []string{"MIT"}, Note: "No license.\n"}}

	var stdout, stderr strings.Builder
	code := run([]string{"-dir", filepath.Join(root, "main"), "-generated"}, &stdout, &stderr)
	require.Equal(t, 0, code, stderr.String())
	assert.Equal(t, sha("No license.\n")+"  example.com/dep@local/NOTE.txt\n", stdout.String())
}

// License text that wraps onto a line starting with "COPYRIGHT" is the
// license's own text: without it the license no longer matches.
func TestCopyrightWrappedLicenseText(t *testing.T) {
	bsd := readTestdata(t, "bsd-3-clause.txt")
	wrapped := strings.Replace(bsd, "THE COPYRIGHT HOLDERS AND CONTRIBUTORS\n\"AS IS\" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT\n",
		"THE\nCOPYRIGHT HOLDERS AND CONTRIBUTORS \"AS IS\" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT\n", 1)
	require.NotEqual(t, bsd, wrapped)
	dir := mkfiles(t, t.TempDir(), map[string]string{"LICENSE": wrapped})
	_, problems := collect([]pkg{lib("example.com/w", "v1.0.0", dir, "")}, firstParty, nil)
	assert.Empty(t, problems)
}

// A copyright statement on the same line as the license's first sentence is
// checked on its own: the license text after it does not exempt it.
func TestCopyrightSharingALine(t *testing.T) {
	mit := readTestdata(t, "mit.txt")
	bsd := readTestdata(t, "bsd-3-clause.txt")
	licenses := map[string]struct{ text, first string }{
		"mit": {mit, "Permission is hereby granted"},
		"bsd": {bsd, "Redistribution and use"},
	}
	cases := map[string]bool{
		"Copyright 2024 Acme, for non-commercial use only. ": true,
		"COPYRIGHT 2024 ACME. NO COMMERCIAL USE. ":           true,
		"Copyright 2024 Acme. ":                              false,
		"Copyright (c) 2024 Acme. All rights reserved. ":     false,
	}
	for name, l := range licenses {
		require.Contains(t, l.text, l.first)
		for statement, restricted := range cases {
			t.Run(name+"/"+statement, func(t *testing.T) {
				text := strings.Replace(l.text, l.first, statement+l.first, 1)
				dir := mkfiles(t, t.TempDir(), map[string]string{"LICENSE": text})
				_, problems := collect([]pkg{lib("example.com/s", "v1.0.0", dir, "")}, firstParty, nil)
				if restricted {
					require.Len(t, problems, 1)
					assert.Contains(t, problems[0], "needs review: "+strconv.Quote(strings.TrimSpace(statement)))
				} else {
					assert.Empty(t, problems)
				}
			})
		}
	}
}

// A copyright statement is checked wherever it starts inside a license
// match, not only at the start of a line, and across line breaks.
func TestCopyrightStatementAnywhere(t *testing.T) {
	licenses := map[string]struct{ file, first, title string }{
		"mit":    {"mit.txt", "Permission is hereby granted", "MIT License"},
		"bsd2":   {"bsd-2-clause.txt", "Redistribution and use", "BSD License"},
		"bsd3":   {"bsd-3-clause.txt", "Redistribution and use", "BSD License"},
		"apache": {"apache-2.0.txt", "Apache License", "Apache License"},
	}
	restricted := map[string]string{
		"wrapped":  "Copyright 2024 Acme,\nfor non-commercial use only.\n",
		"prefixed": "%s Copyright 2024 Acme, for non-commercial use only. ",
		// Not a copyright form at all, in its own paragraph in the slot.
		"paragraph": "Copyright 2024 Acme.\n\nFor non-commercial use only.\n\n",
		// Lowercase with no year: not a statement form, but slot text.
		"lowercase": "copyright acme, for non-commercial use only.\n",
	}
	for name, l := range licenses {
		text := readTestdata(t, l.file)
		require.Contains(t, text, l.first)
		for kind, statement := range restricted {
			if strings.Contains(statement, "%s") {
				statement = fmt.Sprintf(statement, l.title)
			}
			t.Run(name+"/"+kind, func(t *testing.T) {
				text := strings.Replace(text, l.first, statement+l.first, 1)
				dir := mkfiles(t, t.TempDir(), map[string]string{"LICENSE": text})
				_, problems := collect([]pkg{lib("example.com/s", "v1.0.0", dir, "")}, firstParty, nil)
				assert.NotEmpty(t, problems)
				// The problem names the first unmatched text, which can be
				// "BSD License", a title the gate does not know; the
				// statement must be among them.
				_, unmatched, ok := classify([]byte(text))
				require.True(t, ok)
				assert.True(t, slices.ContainsFunc(unmatched, func(u string) bool {
					return strings.Contains(u, "non-commercial use only")
				}), "%q", unmatched)
			})
		}
	}
}

// Harmless wrapped and prefixed copyright statements pass.
func TestCopyrightStatementAnywhereHarmless(t *testing.T) {
	mit := readTestdata(t, "mit.txt")
	bsd := readTestdata(t, "bsd-3-clause.txt")
	cases := map[string]string{
		"mit/wrapped":   strings.Replace(mit, "Permission is hereby granted", "Copyright 2024 Acme,\nAll rights reserved.\nPermission is hereby granted", 1),
		"mit/prefixed":  strings.Replace(mit, "The MIT License (MIT)\n", "MIT License Copyright (c) 2024 Acme <a@acme.example>.\n", 1),
		"bsd/wrapped":   strings.Replace(bsd, "Redistribution and use", "Copyright 2024 Acme Corp,\nand Example Contributors.\n\nRedistribution and use", 1),
		"bsd/same-line": strings.Replace(bsd, "Redistribution and use", "Copyright (C) 2024 Acme. Redistribution and use", 1),
		"mit/mid-line":  strings.Replace(mit, "Permission is hereby granted", "COPYRIGHT 2024 ACME.\nPermission is hereby granted", 1),
		// Two statements on one line are checked one at a time.
		"mit/two-on-a-line": strings.Replace(mit, "Permission is hereby granted", "Copyright 2024 Acme. All rights reserved. Copyright 2023 Bar.\nPermission is hereby granted", 1),
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			dir := mkfiles(t, t.TempDir(), map[string]string{"LICENSE": text})
			_, problems := collect([]pkg{lib("example.com/h", "v1.0.0", dir, "")}, firstParty, nil)
			assert.Empty(t, problems)
		})
	}
}

// Every license text in testdata and texts/ passes as is: its own uses of
// "copyright" ("copyright notice", "COPYRIGHT HOLDERS") are not statements
// with terms.
func TestLicenseTextsHaveNoStatements(t *testing.T) {
	var files []string
	for _, glob := range []string{"testdata/*.txt", "texts/*.txt"} {
		m, err := filepath.Glob(glob)
		require.NoError(t, err)
		files = append(files, m...)
	}
	for _, f := range files {
		if strings.Contains(f, "commons-clause") || strings.Contains(f, "noncommercial") {
			continue // fragments for other tests
		}
		t.Run(f, func(t *testing.T) {
			data, err := os.ReadFile(f)
			require.NoError(t, err)
			ids, unmatched, ok := classify(data)
			require.True(t, ok)
			assert.NotEmpty(t, ids)
			assert.Empty(t, unmatched)
		})
	}
}

// A statement that starts after the license text has begun, in a slot in the
// middle of a license, is checked with the rest of the slot's text.
func TestCopyrightStatementInMidSlot(t *testing.T) {
	bsd := readTestdata(t, "bsd-3-clause.txt")
	text := strings.Replace(bsd, "Neither the name of Google LLC nor", "Neither the name of Google LLC, Copyright 2024 Acme, for non-commercial use only, nor", 1)
	require.NotEqual(t, bsd, text)
	ids, unmatched, ok := classify([]byte(text))
	require.True(t, ok)
	assert.Equal(t, []string{"BSD-3-Clause"}, ids)
	assert.True(t, slices.ContainsFunc(unmatched, func(u string) bool {
		return strings.Contains(u, "Copyright 2024 Acme, for non-commercial use only,")
	}), "%q", unmatched)
}

// A Go package named licenses is not a REUSE LICENSES/ directory: only the
// exact upper-case name is.
func TestLicensesPackageDirectory(t *testing.T) {
	dir := mkfiles(t, t.TempDir(), map[string]string{
		"LICENSE":                "@mit.txt",
		"licenses/classifier.go": "package licenses",
	})
	pkgs := []pkg{
		lib("example.com/lic", "v1.0.0", dir, ""),
		lib("example.com/lic", "v1.0.0", dir, "licenses"),
	}
	entries, problems := collect(pkgs, firstParty, nil)
	assert.Empty(t, problems)
	require.Len(t, entries, 1)
	assert.Equal(t, []string{"LICENSE"}, entries[0].Files)
	assert.Equal(t, licenseFile, fileKindOf("LICENSES/x.go"))
	assert.NotEqual(t, licenseFile, fileKindOf("licenses/x.go"))
}

// Checking concatenated licenses takes time linear in the file's size:
// each match is aligned with its own pattern, a bounded number of pattern
// states at each word. Checking the file once rescanned it for every probe,
// so the time grew with the square of its size.
func TestClassifyWorkIsLinear(t *testing.T) {
	mit, err := os.ReadFile(filepath.Join("testdata", "mit.txt"))
	require.NoError(t, err)
	bsd, err := os.ReadFile(filepath.Join("testdata", "bsd-3-clause.txt"))
	require.NoError(t, err)
	work := func(copies int) int64 {
		var data []byte
		for range copies {
			data = append(append(append(data, mit...), '\n'), bsd...)
			data = append(data, '\n')
		}
		before := alignWork.Load()
		ids, unmatched, ok := classify(data)
		require.True(t, ok)
		assert.ElementsMatch(t, []string{"BSD-3-Clause", "MIT"}, ids)
		assert.Empty(t, unmatched)
		return alignWork.Load() - before
	}
	small, large := work(4), work(16)
	require.NotZero(t, small)
	assert.LessOrEqual(t, large, 5*small, "4 copies: %d states, 16 copies: %d states", small, large)
}
