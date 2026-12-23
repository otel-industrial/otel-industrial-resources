package main

// allowed is the license allow-list, by SPDX ID, for third-party code linked
// into a release binary: Apache-2.0, the project license, plus the CNCF
// allow-list (cncf/foundation
// policies-guidance/allowed-third-party-license-policy.md, "Approved Licenses
// for Allowlist", last changed in f196b95, 2026-09-07). Any other license is
// allowed only for the modules an exception below names.
//
// The CNCF list also names the Google patent license for Go
// (https://golang.org/PATENTS). It has no SPDX ID, so Go's PATENTS file is
// accepted through reviewedNotices instead.
var allowed = map[string]bool{
	"Apache-2.0": true,

	"0BSD":                 true,
	"BSD-2-Clause":         true,
	"BSD-2-Clause-FreeBSD": true,
	"BSD-3-Clause":         true,
	"MIT":                  true,
	"MIT-0":                true,
	"ISC":                  true,
	"OpenSSL":              true,
	"OpenSSL-standalone":   true,
	"PSF-2.0":              true,
	"Python-2.0":           true,
	"Python-2.0.1":         true,
	"PostgreSQL":           true,
	"SSLeay-standalone":    true,
	"UPL-1.0":              true,
	"X11":                  true,
	"Zlib":                 true,
}

// sourceRequired lists the licenses whose terms require a binary distribution
// to say where the source can be obtained (MPL-2.0 section 3.2, EPL-2.0
// section 3.2). An entry under one of them must have a public source URL.
var sourceRequired = map[string]bool{
	"MPL-2.0": true,
	"EPL-2.0": true,
}

// reviewedNotices are the notice files (NOTICE, PATENTS and the like) that a
// person reviewed because they hold text noticeText does not know, by the
// SHA-256 of their content, with what that text is. An entry covers every
// module that ships the same content. A changed file needs a new review.
var reviewedNotices = map[string]string{
	"96f408bfae65bf137fc2525d3ecb030271c50c1e90799f87abf8846d8dd505cc": "Go and golang.org/x PATENTS: Google's patent grant for Go",
	"497fcdb9fae55924c12f55f05cbe83a096662e5c591d79b74e4a8f23bab5ffee": "github.com/prometheus/procfs: what the project is, SoundCloud attribution",
	"600244c8052c8c1d307043fafacbc83b429c171dd8e08f5a537c0a54014585ee": "github.com/prometheus/common: what the project is, SoundCloud attribution",
	"6c79faa15168885fb88a316ae0df18f486deafddefdc16826cdc56dfbd421e24": "github.com/prometheus/client_model: what the project is, SoundCloud attribution",
	"8548bfb2bc1913396df38c548a6ec60b8dbcac3b0800485a40569c8bdd184471": "github.com/prometheus/client_golang: what the project is, attributions for SoundCloud, perks and Go protobuf",
	"69b2d8ca988fc62b41cd6217562c7804aed88826c393f40512e22e4aaa5ea38f": "sigs.k8s.io/randfill: contributors who had not signed the CNCF CLA",
	"63fcd8c8fade93c400833989fd31142ac277c4c1318cbd87b2ab4511c882b9a0": "github.com/elastic/go-grok v0.3.1: license texts of its dependencies",
	"eba7a80272b39a1711fc86e0c962f05c81eabf187e477d657163ca4445177de5": "github.com/elastic/lunes v0.2.2: license texts of its dependencies",
}

// exception widens the gate for one module, after a person reviewed it. Each
// says why in a comment, citing the CNCF exception where there is one.
type exception struct {
	// Module is the module path. Version, if set, limits the exception to
	// that exact version, so a version bump fails the gate again until
	// someone reviews it.
	Module  string
	Version string

	// Licenses are allowed for this module, beyond the allow-list. With
	// NoLicenseFile, they are also the licenses the index lists for it.
	Licenses []string

	// NoLicenseFile accepts packages of this module that have no license
	// file. Headers, Texts and Note then carry what notices exist.
	NoLicenseFile bool

	// ReviewedText accepts a license file that has text beyond the license
	// and copyright lines, by its path in the module and the SHA-256 of the
	// reviewed content. A changed file needs a new review.
	ReviewedText map[string]string

	// Headers are source files, by path in the module, whose leading comment
	// block (copyright and license header) is shipped as
	// <path>.license-header.
	Headers []string
	// Texts are full license texts, by SPDX ID, shipped as
	// LICENSE.<id>.txt from texts/ (copied from spdx/license-list-data
	// v3.29.0).
	Texts []string
	// Note is shipped as NOTE.txt.
	Note string
}

var exceptions = []exception{
	// MPL-2.0. The CNCF Governing Board approved this module for all CNCF
	// projects on 2022-04-12 (cncf/foundation#297; listed again as
	// hashicorp/go-version on 2023-06-27), when it is fetched at build time
	// rather than stored in the repo, as here.
	{Module: "github.com/hashicorp/go-version", Licenses: []string{"MPL-2.0"}},

	// MPL-2.0. The CNCF Governing Board approved this module for all CNCF
	// projects on 2019-03-11, under the same build-time condition.
	{Module: "github.com/hashicorp/golang-lru", Licenses: []string{"MPL-2.0"}},

	// MPL-2.0. CNCF's exceptions list github.com/hashicorp/golang-lru
	// (MPL-2.0, all CNCF projects, approved 2019-03-11, when fetched at build
	// time) but not the /v2 module path. The maintainers take that exception
	// as covering /v2, pending confirmation from CNCF: same repo, same
	// author, same license, and /v2 is only the Go major-version module path.
	// The entry also records the review of simplelru/LICENSE_list, a
	// BSD-3-Clause license for list.go that starts "This license applies to
	// simplelru/list.go".
	{
		Module:   "github.com/hashicorp/golang-lru/v2",
		Licenses: []string{"MPL-2.0"},
		ReviewedText: map[string]string{
			"simplelru/LICENSE_list": "6d462371baa8649492b06f51f154dba9b25d2ac9548369b8b4fdbbbb85f2f75d",
		},
	},

	// LICENSE concatenates the licenses of code the module includes. The
	// text beyond them is "Files: <dir>/*" lines saying which license covers
	// which directory. Same content from v1.20.3 to v1.20.5.
	{
		Module: "github.com/klauspost/compress",
		ReviewedText: map[string]string{
			"LICENSE": "0d9e582ee4bff57bf1189c9e514e6da7ce277f9cd3bc2d488b22fbb39a6d87cf",
		},
	},

	// LICENSE is BSD-3-Clause for gopsutil and for Go's
	// encoding/binary/binary.go, which it copies. The text beyond them is two
	// sentences saying so. Same content from v4.26.6 to v4.26.10.
	{
		Module: "github.com/shirou/gopsutil/v4",
		ReviewedText: map[string]string{
			"LICENSE": "ad1e64b82c04fb2ee6bfe521bff01266971ffaa70500024d4ac767c6033aafb9",
		},
	},

	// The YAML libraries carry libyaml's MIT license next to their own. The
	// text beyond the licenses says which files were ported from libyaml and
	// which license covers the rest ("This project is covered by two
	// different licenses: MIT and Apache.", "The following files were ported
	// to Go from C files of libyaml, ..."). sigs.k8s.io/yaml embeds forks of
	// both and says so the same way.
	{
		Module: "go.yaml.in/yaml/v2",
		ReviewedText: map[string]string{
			"LICENSE.libyaml": "a94710b55e03b5285f77d048c5ba61bb9d6ee04a06c0eb90e68821e11b0c707a",
		},
	},
	{
		Module: "go.yaml.in/yaml/v3",
		ReviewedText: map[string]string{
			"LICENSE": "d18f6323b71b0b768bb5e9616e36da390fbd39369a81807cca352de4e4e6aa0b",
		},
	},
	{
		Module: "gopkg.in/yaml.v3",
		ReviewedText: map[string]string{
			"LICENSE": "d18f6323b71b0b768bb5e9616e36da390fbd39369a81807cca352de4e4e6aa0b",
		},
	},
	{
		Module: "sigs.k8s.io/yaml",
		ReviewedText: map[string]string{
			"LICENSE": "5dc79da695aea39a47245008a168e3f7d461b686da8bec299fd55fee0393cbcc",
		},
	},

	// LICENSE is BSD-2-Clause. The only text beyond the license and its
	// copyright lines is the line "xxHash Library" between them, naming the
	// library the code is ported from; BSD-2-Clause's copyright slot absorbs
	// it.
	{
		Module: "github.com/zeebo/xxh3",
		ReviewedText: map[string]string{
			"LICENSE": "f19854b341534d1f2314c0c70d9cd2bb4fa1f7c86fffdc4444ca33cccce412ba",
		},
	},

	// LICENSE is Apache-2.0 for the module and BSD-3-Clause for its
	// internal/golang/* fork of encoding/json, with a line before each saying
	// which files it covers.
	{
		Module: "sigs.k8s.io/json",
		ReviewedText: map[string]string{
			"LICENSE": "ef523ecf6292d4b80e02e6003dcbaf386e774efe70e8607ad762b1437d1f383b",
		},
	},

	// TEMPORARY. The Sparkplug receiver module has no license file, so the
	// gate would fail iiot-sparkplug and industrial-gateway-full. The
	// maintainers chose to ship it under this exception until upstream adds
	// a license; removing this entry is the goal once it does. What licensing
	// exists is
	// in two file headers: sparkplug/topic.go is Apache-2.0 (Caspar Water
	// Company, LLC), and sparkplug/proto/sparkplug_3.pb.go, generated from
	// the Eclipse Sparkplug payload definition, is EPL-2.0 (Cirrus Link
	// Solutions and others). The notices ship both headers, the full
	// Apache-2.0 and EPL-2.0 texts, and a note that the other files carry no
	// license. Pinned to the reviewed version, so moving the pin
	// (make update-sparkplug) fails the gate until this is reviewed again.
	{
		Module:        "github.com/jmacd/opentelemetry-mqtt-sparkplug",
		Version:       "v0.0.0-20260526170218-8540b400c6d8",
		NoLicenseFile: true,
		Licenses:      []string{"Apache-2.0", "EPL-2.0"},
		Headers: []string{
			"sparkplug/proto/sparkplug_3.pb.go",
			"sparkplug/topic.go",
		},
		Texts: []string{"EPL-2.0", "Apache-2.0"},
		Note: `This module has no license file. Two of its files carry license headers,
shipped here as *.license-header:

  sparkplug/proto/sparkplug_3.pb.go  EPL-2.0, Copyright (c) 2012-2022 Cirrus
                                     Link Solutions and others (generated
                                     from the Eclipse Sparkplug payload
                                     definition)
  sparkplug/topic.go                 Apache-2.0, Copyright (c) Caspar Water
                                     Company, LLC

LICENSE.EPL-2.0.txt and LICENSE.Apache-2.0.txt are the full license texts.
The module's remaining files carry no license. The source of this version is
at the URL in the source column of index.txt.
`,
	},
}
