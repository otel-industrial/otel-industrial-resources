// Command thirdpartynotices checks the licenses of the third-party code linked
// into a Go binary and, with -out, collects the notices its licenses require.
//
// The source of truth is `go list -deps` on the binary's main package, run
// with the caller's GOOS, GOARCH, CGO_ENABLED and GOFLAGS, plus -tags. That is
// the set of packages the build links, which is smaller than the go.mod graph.
// For every linked package outside the standard library, the main module and
// -first-party, it takes each license and notice file in the package's
// directory and every parent directory up to its module root, plus every file
// in a LICENSES/ directory there (the REUSE layout). Every package must be
// covered by at least one license file, every license file must be identified
// (github.com/google/licensecheck) with no text beyond the license and
// copyright lines, and every license must be on the allow-list. allowlist.go
// holds the allow-list and the per-module exceptions to these rules. Any
// failure exits 1 and writes nothing.
//
// With -out, it copies those files verbatim to <out>/<module>@<version>/,
// adds the Go toolchain's LICENSE and PATENTS as go@<version>/, and writes
// <out>/index.txt with one line per entry: module, version, licenses and
// where the source can be obtained.
//
//	thirdpartynotices -dir <main package dir> [-tags t1,t2] [-first-party prefix] [-out dir] [-title text]
package main

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/google/licensecheck"
	gomodule "golang.org/x/mod/module"
)

// coverageThreshold is the share of a license file's words, in percent, that
// licensecheck must match for the file to count as identified. pkg.go.dev
// uses the same value. It is only a first filter: a file that passes it must
// also have no unmatched text beyond copyright lines, titles and separators,
// since a clause appended to a license (Commons Clause, a non-commercial
// condition) can stay above it.
const coverageThreshold = 75

// texts holds full license texts that exceptions ship.
//
//go:embed texts/*.txt
var texts embed.FS

var (
	// LICENSE, LICENCE, LICENSES, UNLICENSE and COPYING, alone or with a
	// suffix such as LICENSE.txt, LICENSE-MIT or LICENSE.libyaml, and
	// MIT-LICENSE style names.
	licenseName = regexp.MustCompile(`(?i)^(((un)?licen[cs]es?|copying)([-._].*)?|.+[-_]licen[cs]es?([-._].*)?)$`)
	// Notices are copied, and scanned for restrictive terms but not
	// classified. PATENTS carries Go's patent grant.
	noticeName = regexp.MustCompile(`(?i)^(notice|patents|copyright|eula|terms)([-._].*)?$`)
	// Source files whose names happen to match, such as license.go.
	sourceExt = regexp.MustCompile(`(?i)\.(go|s|c|h|cc|cpp|proto|sh|py|js|ts|json|ya?ml|html|tmpl|tpl)$`)

	// Lines of a license file that licensecheck did not match but that are
	// not terms: separators, copyright lines, and a license's title.
	blankLine = regexp.MustCompile(`^[\p{P}\p{S}\s]*$`)
	// A copyright line is "Copyright", "(c)" or "©", then years, holder names,
	// emails and URLs, and optionally "All rights reserved". termsWord in the
	// part before that phrase means the line states terms, not a copyright.
	copyrightLine = regexp.MustCompile(`(?i)^[\p{P}\p{S}\s]*(copyright\b|\(c\)|©)(.*?)([\p{P}\s]*all\s+rights\s+reserved)?[\p{P}\p{S}\s]*$`)
	// Where a copyright statement starts, at a word boundary: "copyright"
	// in any case, "(c)", "(C)" or "©". "Copyright (c)" and "Copyright ©"
	// are one form, not two statements. Lowercase "copyright" in license text
	// ("copyright notice", "copyright license to reproduce") gives a
	// statement that ends at the next word the license needs, or that
	// matches the license's own text. The form is submatch 1.
	statementStart = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])((?i:copyright)(?:\s*(?:\([cC]\)|©))?|\([cC]\)|©)`)
	// License wording that names the holder, as in BSD-3-Clause's "Neither
	// the name of the copyright holder nor ...". A lowercase "copyright"
	// that it follows does not start a statement.
	holderWord   = regexp.MustCompile(`^\s+(holders?|owners?)\b`)
	reservedLine = regexp.MustCompile(`(?i)^[\p{P}\p{S}\s]*all\s+rights\s+reserved[\p{P}\p{S}\s]*$`)
	termsWord    = regexp.MustCompile(`(?i)\b(licen[cs](e|ed|es|ing|or|ee)?|use[ds]?|using|commercial(ly)?|non-?commercial|permi(ssion|ssions|tted|ts?)|prohibit(ed|s)?|forbid(s|den)?|may|must|shall|not|no|only|except|grant(ed|s)?|allow(ed|s)?|restrict(ed|ion|ions|s)?|terms?|conditions?|subject|rights?)\b`)
	// Restrictive terms in a notice file, outside any license licensecheck
	// matches there.
	restrictiveTerm = regexp.MustCompile(`(?i)\b(non-?commercial|commercial\s+use|prohibit(ed|s)?|not\s+(be\s+)?permitted|may\s+not\s+be\s+used|field\s+of\s+use|evaluation\s+(only|purposes?|use)|personal\s+use\s+only|internal\s+use\s+only|not\s+for\s+(resale|production)|in\s+production|research\s+(use|purposes?)\s+only)\b`)
	titleLine       = regexp.MustCompile(`(?i)^[\p{P}\p{S}\s]*(the\s+)?(mit|isc|bsd[\s-]+[234][\s-]clause|apache)\s+licen[cs]e(\s*\((mit|bsd)\))?(,?\s*version\s*2\.0)?[\p{P}\p{S}\s]*$`)
)

type module struct {
	Path    string
	Version string
	Dir     string
	Main    bool
	Replace *module
}

// pkg is the part of `go list -json` output this command reads.
type pkg struct {
	ImportPath string
	Dir        string
	Standard   bool
	Module     *module
}

// entry is one linked module, or the Go toolchain.
type entry struct {
	Path     string
	Version  string   // "local" for a module replaced by a directory
	Dir      string   // module root on disk
	Files    []string // license and notice files, slash-separated, relative to Dir
	Licenses []string // SPDX IDs found in the license files
	Source   string   // where the source of this version can be obtained
	// Generated holds files an exception adds, by path relative to the
	// entry's notices directory.
	Generated map[string][]byte
}

func (e *entry) key() string { return e.Path + "@" + e.Version }

// isLicensesDir reports whether a directory name is a REUSE-style LICENSES
// directory, every file of which is a license file. The match is exact:
// a Go package named licenses is not one.
func isLicensesDir(name string) bool { return name == "LICENSES" }

type fileKind int

const (
	notLicenseFile fileKind = iota
	licenseFile
	noticeFile
)

func kindOf(name string) fileKind {
	switch {
	case sourceExt.MatchString(name):
		return notLicenseFile
	case licenseName.MatchString(name):
		return licenseFile
	case noticeName.MatchString(name):
		return noticeFile
	}
	return notLicenseFile
}

// scan returns the license and notice files in dir and its parents up to and
// including root, relative to root, and how many of them are license files.
// root must contain dir.
func scan(dir, root string) (files []string, licenses int, err error) {
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, 0, fmt.Errorf("package directory %q is outside module root %q", dir, root)
	}
	for {
		des, err := os.ReadDir(dir)
		if err != nil {
			return nil, 0, err
		}
		for _, de := range des {
			if de.IsDir() && isLicensesDir(de.Name()) {
				sub := filepath.Join(dir, de.Name())
				subs, err := os.ReadDir(sub)
				if err != nil {
					return nil, 0, err
				}
				for _, f := range subs {
					if !f.Type().IsRegular() {
						continue
					}
					r, err := filepath.Rel(root, filepath.Join(sub, f.Name()))
					if err != nil {
						return nil, 0, err
					}
					files = append(files, filepath.ToSlash(r))
					licenses++
				}
				continue
			}
			if !de.Type().IsRegular() {
				continue
			}
			k := kindOf(de.Name())
			if k == notLicenseFile {
				continue
			}
			if k == licenseFile {
				licenses++
			}
			r, err := filepath.Rel(root, filepath.Join(dir, de.Name()))
			if err != nil {
				return nil, 0, err
			}
			files = append(files, filepath.ToSlash(r))
		}
		if dir == root {
			return files, licenses, nil
		}
		dir = filepath.Dir(dir)
	}
}

// fileKind of a path relative to a module root: every file in a LICENSES/
// directory is a license file.
func fileKindOf(rel string) fileKind {
	parts := strings.Split(rel, "/")
	for _, d := range parts[:len(parts)-1] {
		if isLicensesDir(d) {
			return licenseFile
		}
	}
	return kindOf(parts[len(parts)-1])
}

// classify returns the SPDX IDs in a license file and the lines licensecheck
// did not match that are not copyright lines, titles or separators. ok is
// false if the file is not mostly license text that licensecheck recognizes.
func classify(data []byte) (ids, unmatched []string, ok bool) {
	data = normalizeSpace(data)
	cov := licensecheck.Scan(data)
	if cov.Percent < coverageThreshold || len(cov.Match) == 0 {
		return nil, nil, false
	}
	matches := append([]licensecheck.Match(nil), cov.Match...)
	sort.Slice(matches, func(i, j int) bool { return matches[i].Start < matches[j].Start })
	seen := map[string]bool{}
	var rest strings.Builder
	last := 0
	for _, m := range matches {
		if !seen[m.ID] {
			seen[m.ID] = true
			ids = append(ids, m.ID)
		}
		if m.Start > last {
			rest.Write(data[last:m.Start])
			rest.WriteByte('\n')
		}
		if m.End > last {
			last = m.End
		}
	}
	rest.Write(data[last:])
	// Text passes if it is blank, a copyright line, a title or the
	// license's own words, or if it splits at a word into two such parts
	// ("Copyright 2024 Acme. Apache License").
	ok1 := func(t string) bool {
		return t == "" || blankLine.MatchString(t) || isCopyrightLine(t) || titleLine.MatchString(t) || inLicenseText(t, ids)
	}
	passes := func(t string) bool {
		if ok1(t) {
			return true
		}
		for i := 0; i < len(t); i++ {
			if t[i] == ' ' && ok1(t[:i]) && ok1(t[i+1:]) {
				return true
			}
		}
		return false
	}
	// Unmatched text is checked a line at a time.
	for _, line := range strings.Split(rest.String(), "\n") {
		if t := strings.TrimSpace(line); !passes(t) {
			unmatched = append(unmatched, t)
		}
	}
	// A license's copyright slot matches any text, so text in one would pass
	// as matched. In each match, the words at its start that the license
	// does not need (absorbed) are checked like unmatched text, a paragraph
	// or copyright statement at a time. A copyright statement that starts
	// later in a match is checked too, up to the first word the license
	// needs. Text outside the matches was checked above.
	// Matched text that a slot absorbed is checked a segment at a time,
	// across line breaks, so a statement wrapped onto a second line is
	// checked whole.
	addSegment := func(seg string) {
		if t := strings.Join(strings.Fields(seg), " "); !passes(t) && !slices.Contains(unmatched, t) {
			unmatched = append(unmatched, t)
		}
	}
	for _, m := range matches {
		from, end := absorbed(data, m)
		for _, seg := range segments(data[from:end]) {
			addSegment(seg)
		}
		for _, loc := range forms(data[end:m.End]) {
			for _, seg := range segments([]byte(statement(data, end+loc[2], m))) {
				addSegment(seg)
			}
		}
	}
	return ids, unmatched, true
}

var (
	lreWords     map[string]string
	lreWordsOnce sync.Once
	// LRE syntax that is not license text: template directives, comments
	// and wildcards.
	lreSyntax = regexp.MustCompile(`(?s)\{\{[^}]*\}\}|//\*\*.*?\*\*//|__[0-9]+__`)
	nonWord   = regexp.MustCompile(`[^a-z0-9]+`)
)

// words lowercases s and reduces it to its words, space-separated.
func words(s string) string {
	return strings.TrimSpace(nonWord.ReplaceAllString(strings.ToLower(s), " "))
}

// inLicenseText reports whether line's words appear in a row in the
// licensecheck pattern of one of the licenses ids.
func inLicenseText(line string, ids []string) bool {
	lreWordsOnce.Do(func() {
		lreWords = map[string]string{}
		for _, l := range licensecheck.BuiltinLicenses() {
			// An ID can have several entries, such as its URLs, which have
			// no LRE.
			if l.LRE != "" {
				lreWords[l.ID] += " " + words(lreSyntax.ReplaceAllString(l.LRE, " ")) + " "
			}
		}
	})
	w := " " + words(line) + " "
	for _, id := range ids {
		if strings.Contains(lreWords[id], w) {
			return true
		}
	}
	return false
}

// maxSlotWords bounds how many words absorbed and statement look at, and so
// how many times they scan the file.
const maxSlotWords = 400

// paragraphBreak separates paragraphs.
var paragraphBreak = regexp.MustCompile(`\n[ \t\r]*\n`)

// wordsIn returns the [start, end) offsets of the words in data[from:to], at
// most maxSlotWords of them.
func wordsIn(data []byte, from, to int) [][2]int {
	var words [][2]int
	for i := from; i < to && len(words) < maxSlotWords; {
		for i < to && unicode.IsSpace(rune(data[i])) {
			i++
		}
		j := i
		for j < to && !unicode.IsSpace(rune(data[j])) {
			j++
		}
		if j > i {
			words = append(words, [2]int{i, j})
		}
		i = j
	}
	return words
}

// probeScan is the scan keeps uses; a test replaces it to see what each probe
// scans.
var probeScan = licensecheck.Scan

// keeps reports whether license m still matches all of its text once
// data[a:b] is replaced by a space: a match of m's license runs from at most
// the first word after the cut, or m's start if that is earlier, to m's end.
// The cut lies inside m, so only m's own text is scanned again, not the whole
// file; scanning the whole file for every probe made the gate's time grow
// with the square of the file's size.
func keeps(data []byte, m licensecheck.Match, a, b int) bool {
	s := m.Start
	window := data[s:m.End]
	without := append(append(append([]byte(nil), window[:a-s]...), ' '), window[b-s:]...)
	shift := b - a - 1
	first := b
	for first < m.End && unicode.IsSpace(rune(data[first])) {
		first++
	}
	from := 0
	if a <= s {
		from = first - shift - s
	}
	for _, x := range probeScan(without).Match {
		if x.ID == m.ID && x.Start <= from && x.End >= m.End-s-shift {
			return true
		}
	}
	return false
}

// absorbed returns where the text at the start of match m that the license
// does not need begins and ends. It begins at m's start, and ends at the
// start of the first word, after the first, that m's license needs: without
// it, the license no longer matches all of its text. The first word is kept,
// since a license may need it to start. What lies between is what a
// copyright slot absorbed. A slot after a needed title ("ISC License") is
// not in that span; the statements in it are checked by statement.
func absorbed(data []byte, m licensecheck.Match) (from, to int) {
	from = m.Start
	words := wordsIn(data, from, m.End)
	for _, w := range words[min(1, len(words)):] {
		if !keeps(data, m, w[0], w[1]) {
			return from, w[0]
		}
	}
	return from, from
}

// forms returns where each copyright statement form in b starts and ends,
// as submatch 1 of statementStart, without a lowercase "copyright" that
// "holder", "holders", "owner" or "owners" follows.
func forms(b []byte) [][]int {
	var out [][]int
	for _, loc := range statementStart.FindAllSubmatchIndex(b, -1) {
		if string(b[loc[2]:loc[3]]) == "copyright" && holderWord.Match(b[loc[3]:]) {
			continue
		}
		out = append(out, loc)
	}
	return out
}

// segments splits text into its paragraphs, and those at each copyright
// statement.
func segments(text []byte) []string {
	var out []string
	for _, para := range paragraphBreak.Split(string(text), -1) {
		cut := 0
		for _, loc := range forms([]byte(para)) {
			out = append(out, para[cut:loc[2]])
			cut = loc[2]
		}
		out = append(out, para[cut:])
	}
	return out
}

// statement returns the copyright statement that starts at data[start],
// inside match m: the first word, and each next word up to the first one
// license m needs or the next statement. It runs across paragraphs, since a
// slot can absorb a paragraph of terms after the statement. License text
// cannot go, so "COPYRIGHT HOLDERS AND CONTRIBUTORS" in a BSD disclaimer
// gives a short statement.
func statement(data []byte, start int, m licensecheck.Match) string {
	words := wordsIn(data, start, m.End)
	if len(words) == 0 {
		return ""
	}
	// Where the next statements start: "Copyright (c)" is one form, so its
	// "(c)" does not start another.
	next := map[int]bool{}
	for _, loc := range forms(data[start:m.End]) {
		if start+loc[2] > start {
			next[start+loc[2]] = true
		}
	}
	last := 0
	for k := 1; k < len(words); k++ {
		if next[words[k][0]] {
			break
		}
		if !keeps(data, m, words[0][1], words[k][1]) {
			break
		}
		last = k
	}
	return string(data[start:words[last][1]])
}

// normalizeSpace returns data with Unicode spaces, such as a no-break
// space, made plain spaces, and zero-width characters removed, so that
// neither hides a copyright statement.
func normalizeSpace(data []byte) []byte {
	if !bytes.ContainsFunc(data, func(r rune) bool { return r > unicode.MaxASCII && (unicode.IsSpace(r) || isZeroWidth(r)) }) {
		return data
	}
	return bytes.Map(func(r rune) rune {
		switch {
		case isZeroWidth(r):
			return -1
		case r > unicode.MaxASCII && unicode.IsSpace(r):
			return ' '
		}
		return r
	}, data)
}

func isZeroWidth(r rune) bool {
	return r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\u2060' || r == '\ufeff'
}

// isCopyrightLine reports whether a line is only a copyright statement or
// "All rights reserved", with no terms in it.
func isCopyrightLine(line string) bool {
	if reservedLine.MatchString(line) {
		return true
	}
	m := copyrightLine.FindStringSubmatch(line)
	return m != nil && !termsWord.MatchString(m[2])
}

// restrictive returns the first line of a notice file, outside any license
// licensecheck matches in it, that has a restrictive term, or "".
func restrictive(data []byte) string {
	matches := append([]licensecheck.Match(nil), licensecheck.Scan(data).Match...)
	sort.Slice(matches, func(i, j int) bool { return matches[i].Start < matches[j].Start })
	var rest strings.Builder
	last := 0
	for _, m := range matches {
		if m.Start > last {
			rest.Write(data[last:m.Start])
			rest.WriteByte('\n')
		}
		if m.End > last {
			last = m.End
		}
	}
	rest.Write(data[last:])
	for _, line := range strings.Split(rest.String(), "\n") {
		if restrictiveTerm.MatchString(line) {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

// finish sorts an entry's files, classifies its license files and fills in
// Licenses. ex is the entry's exception, or nil.
func finish(e *entry, ex *exception) (problems []string) {
	sort.Strings(e.Files)
	ids := map[string]bool{}
	for _, f := range e.Files {
		kind := fileKindOf(f)
		data, err := os.ReadFile(filepath.Join(e.Dir, filepath.FromSlash(f)))
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %s: %v", e.key(), f, err))
			continue
		}
		if kind == noticeFile {
			if line := restrictive(data); line != "" && !ex.reviewed(f, data) {
				problems = append(problems, fmt.Sprintf("%s: %s: restrictive terms need review: %q", e.key(), f, line))
			}
			continue
		}
		found, unmatched, ok := classify(data)
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: %s: cannot identify the license", e.key(), f))
		} else if len(unmatched) > 0 && !ex.reviewed(f, data) {
			problems = append(problems, fmt.Sprintf("%s: %s: text beyond the license and copyright lines needs review: %q", e.key(), f, unmatched[0]))
		}
		for _, id := range found {
			ids[id] = true
			if !allowed[id] && !ex.allows(id) {
				problems = append(problems, fmt.Sprintf("%s: %s: %s is not on the license allow-list", e.key(), f, id))
			}
		}
	}
	if ex != nil && ex.NoLicenseFile {
		for _, id := range ex.Licenses {
			ids[id] = true
		}
		problems = append(problems, generate(e, ex)...)
	}
	e.Licenses = nil
	for id := range ids {
		e.Licenses = append(e.Licenses, id)
	}
	sort.Strings(e.Licenses)
	return problems
}

func (ex *exception) allows(id string) bool {
	if ex == nil {
		return false
	}
	for _, l := range ex.Licenses {
		if l == id {
			return true
		}
	}
	return false
}

func (ex *exception) reviewed(file string, data []byte) bool {
	if ex == nil {
		return false
	}
	sum := sha256.Sum256(data)
	return ex.ReviewedText[file] == hex.EncodeToString(sum[:])
}

// findException returns the exception for a module version, or nil.
func findException(exceptions []exception, path, version string) *exception {
	for i := range exceptions {
		ex := &exceptions[i]
		if ex.Module == path && (ex.Version == "" || ex.Version == version) {
			return ex
		}
	}
	return nil
}

// generate fills in e.Generated from an exception's headers, texts and note.
func generate(e *entry, ex *exception) (problems []string) {
	e.Generated = map[string][]byte{}
	for _, f := range ex.Headers {
		data, err := os.ReadFile(filepath.Join(e.Dir, filepath.FromSlash(f)))
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %s: %v", e.key(), f, err))
			continue
		}
		h := leadingComment(data)
		if len(h) == 0 {
			problems = append(problems, fmt.Sprintf("%s: %s: no license header", e.key(), f))
			continue
		}
		e.Generated[f+".license-header"] = h
	}
	for _, id := range ex.Texts {
		data, err := texts.ReadFile("texts/" + id + ".txt")
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: no license text for %s", e.key(), id))
			continue
		}
		e.Generated["LICENSE."+id+".txt"] = data
	}
	if ex.Note != "" {
		e.Generated["NOTE.txt"] = []byte(ex.Note)
	}
	return problems
}

// leadingComment returns the "//" comment lines at the top of a Go source
// file, verbatim, up to the first other line or //go: directive.
func leadingComment(data []byte) []byte {
	n := 0
	for n < len(data) {
		end := bytes.IndexByte(data[n:], '\n')
		if end < 0 {
			end = len(data) - n
		} else {
			end++
		}
		line := data[n : n+end]
		if !bytes.HasPrefix(line, []byte("//")) || bytes.HasPrefix(line, []byte("//go:")) {
			break
		}
		n += end
	}
	return data[:n]
}

// collect builds one entry per linked third-party module and returns every
// problem the gate finds, sorted.
func collect(pkgs []pkg, firstParty string, exceptions []exception) ([]*entry, []string) {
	type acc struct {
		e     *entry
		files map[string]bool
		ex    *exception
	}
	byKey := map[string]*acc{}
	var problems []string
	for _, p := range pkgs {
		m := p.Module
		if p.Standard || m == nil || m.Main {
			continue
		}
		if firstParty != "" && strings.HasPrefix(m.Path, firstParty) {
			continue
		}
		e := &entry{Path: m.Path, Version: m.Version, Dir: m.Dir}
		if r := m.Replace; r != nil {
			e.Dir = r.Dir
			if r.Version != "" {
				e.Path, e.Version = r.Path, r.Version
			} else {
				e.Version = "local"
			}
		}
		a := byKey[e.key()]
		if a == nil {
			a = &acc{e: e, files: map[string]bool{}, ex: findException(exceptions, e.Path, e.Version)}
			byKey[e.key()] = a
		}
		files, licenses, err := scan(p.Dir, a.e.Dir)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %s: %v", e.key(), p.ImportPath, err))
			continue
		}
		if licenses == 0 && (a.ex == nil || !a.ex.NoLicenseFile) {
			problems = append(problems, fmt.Sprintf("%s: no license file for package %s", e.key(), p.ImportPath))
		}
		for _, f := range files {
			a.files[f] = true
		}
	}

	entries := make([]*entry, 0, len(byKey))
	for _, a := range byKey {
		e := a.e
		for f := range a.files {
			e.Files = append(e.Files, f)
		}
		problems = append(problems, finish(e, a.ex)...)
		if e.Version == "local" {
			for _, id := range e.Licenses {
				if sourceRequired[id] {
					problems = append(problems, fmt.Sprintf("%s: %s needs a public source for the linked version, but this module is replaced by a local directory", e.key(), id))
				}
			}
		} else {
			e.Source = proxyURL(e.Path, e.Version)
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Path != entries[j].Path {
			return entries[i].Path < entries[j].Path
		}
		return entries[i].Version < entries[j].Version
	})
	sort.Strings(problems)
	return entries, problems
}

// proxyURL is the module zip for a version on the public Go module proxy.
func proxyURL(path, version string) string {
	p, err := gomodule.EscapePath(path)
	if err != nil {
		p = path
	}
	v, err := gomodule.EscapeVersion(version)
	if err != nil {
		v = version
	}
	return "https://proxy.golang.org/" + p + "/@v/" + v + ".zip"
}

// goEntry is the Go toolchain, whose runtime and standard library are linked
// into every binary.
func goEntry(goroot, goversion string) (*entry, []string) {
	e := &entry{Path: "go", Version: goversion, Dir: goroot, Source: "https://go.dev/dl/" + goversion + ".src.tar.gz"}
	files, licenses, err := scan(goroot, goroot)
	if err != nil {
		return e, []string{fmt.Sprintf("%s: %v", e.key(), err)}
	}
	e.Files = files
	problems := finish(e, nil)
	if licenses == 0 {
		problems = append(problems, fmt.Sprintf("%s: no license file in %s", e.key(), goroot))
	}
	return e, problems
}

const indexHeader = `# Third-party software linked into %s.
#
# Each entry's license and notice files are copied verbatim from its source
# into <module>@<version>/ next to this file. The source column gives where
# the source of that exact version can be obtained, which section 3.2 of
# MPL-2.0 and of EPL-2.0 requires for entries under them. Version "local"
# marks a module replaced by a local directory at build time.
#
# module	version	licenses	source
`

// write copies every entry's files into out and writes out/index.txt. out
// must not exist, so a rerun never mixes old and new files.
func write(out, title string, entries []*entry) error {
	if _, err := os.Lstat(out); err == nil {
		return fmt.Errorf("%s already exists", out)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	var index bytes.Buffer
	fmt.Fprintf(&index, indexHeader, title)
	for _, e := range entries {
		dir := filepath.Join(out, filepath.FromSlash(e.key()))
		for _, f := range e.Files {
			if err := copyFile(filepath.Join(e.Dir, filepath.FromSlash(f)), filepath.Join(dir, filepath.FromSlash(f))); err != nil {
				return err
			}
		}
		for f, data := range e.Generated {
			dst := filepath.Join(dir, filepath.FromSlash(f))
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(dst, data, 0o644); err != nil {
				return err
			}
		}
		fmt.Fprintf(&index, "%s\t%s\t%s\t%s\n", e.Path, e.Version, strings.Join(e.Licenses, ", "), e.Source)
	}
	if err := os.WriteFile(filepath.Join(out, generatedManifest), manifest(entries), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "index.txt"), index.Bytes(), 0o644)
}

// generatedManifest lists the files exceptions generate, which are not copied
// from a module, so check-dist-tarball.sh can verify them by content.
const generatedManifest = "generated.sha256"

// manifest returns "<sha256>  <module>@<version>/<file>" lines, in
// sha256sum's format, for every generated file of entries, sorted by path.
func manifest(entries []*entry) []byte {
	var lines []string
	for _, e := range entries {
		for f, data := range e.Generated {
			sum := sha256.Sum256(data)
			lines = append(lines, hex.EncodeToString(sum[:])+"  "+e.key()+"/"+f+"\n")
		}
	}
	sort.Slice(lines, func(i, j int) bool { return lines[i][66:] < lines[j][66:] })
	return []byte(strings.Join(lines, ""))
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}

func goCmd(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %v\n%s", strings.Join(args, " "), err, stderr.String())
	}
	return out, nil
}

// listPackages returns every package linked into the main package in dir.
func listPackages(dir, tags string) ([]pkg, error) {
	args := []string{"list", "-deps", "-json=ImportPath,Dir,Standard,Module"}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	out, err := goCmd(dir, append(args, ".")...)
	if err != nil {
		return nil, err
	}
	var pkgs []pkg
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p pkg
		if err := dec.Decode(&p); err == io.EOF {
			return pkgs, nil
		} else if err != nil {
			return nil, err
		}
		pkgs = append(pkgs, p)
	}
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("thirdpartynotices", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "directory of the binary's main package (required)")
	tags := fs.String("tags", "", "build tags, as passed to go build")
	firstParty := fs.String("first-party", "", "module path prefix of first-party modules, which are skipped")
	out := fs.String("out", "", "directory to write the notices to; must not exist")
	generated := fs.Bool("generated", false, "print the manifest of exception-generated files ("+generatedManifest+") instead of the summary, and write nothing")
	title := fs.String("title", "", "what the notices are for, for the index header (default: the -dir name and GOOS/GOARCH)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dir == "" || fs.NArg() != 0 {
		fs.Usage()
		return 2
	}

	var env struct{ GOROOT, GOVERSION, GOOS, GOARCH string }
	raw, err := goCmd(*dir, "env", "-json", "GOROOT", "GOVERSION", "GOOS", "GOARCH")
	if err == nil {
		err = json.Unmarshal(raw, &env)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if *title == "" {
		abs, _ := filepath.Abs(*dir)
		*title = fmt.Sprintf("%s %s/%s", filepath.Base(abs), env.GOOS, env.GOARCH)
	}

	pkgs, err := listPackages(*dir, *tags)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	entries, problems := collect(pkgs, *firstParty, exceptions)
	g, goProblems := goEntry(env.GOROOT, env.GOVERSION)
	problems = append(goProblems, problems...)
	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintln(stderr, p)
		}
		fmt.Fprintf(stderr, "%s: %d license problem(s)\n", *title, len(problems))
		return 1
	}

	if *generated {
		if _, err := stdout.Write(manifest(entries)); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}

	counts := map[string]int{}
	for _, e := range entries {
		for _, id := range e.Licenses {
			counts[id]++
		}
	}
	ids := make([]string, 0, len(counts))
	for id := range counts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	summary := make([]string, len(ids))
	for i, id := range ids {
		summary[i] = fmt.Sprintf("%s %d", id, counts[id])
	}
	fmt.Fprintf(stdout, "%s: %d third-party modules, licenses ok (%s)\n", *title, len(entries), strings.Join(summary, ", "))

	if *out != "" {
		if err := write(*out, *title, append([]*entry{g}, entries...)); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
