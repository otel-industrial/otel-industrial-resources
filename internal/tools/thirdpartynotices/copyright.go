package main

import (
	"regexp"
	"strings"
	"unicode"
)

// A copyright line is described by what it may hold, not by words it may
// not: an optional qualifier ("Modified work", "Original work", "Portions",
// "Extensions"), the
// copyright mark ("Copyright", "(c)", "©"), then years and dates, holder
// names, emails and URLs, and optionally "All rights reserved", then
// another statement or nothing. Anything else on the line, such as a second
// sentence, is text the gate cannot account for.
var (
	copyrightStart = regexp.MustCompile(`(?i)^[\p{P}\p{S}\s]*?(?:(?:modified|original|derived)\s+work\s+|(?:portions|parts|extensions|modifications|additions)\s+)?(?:copyright\b|\(c\)|©)`)
	// A qualifier before a copyright mark. classify blanks it, so that the statement after it is checked
	// as a copyright statement wherever licensecheck's match starts.
	statementQualifier = regexp.MustCompile(`(?i)\b(?:(?:modified|original|derived)\s+work|portions|parts|extensions|modifications|additions)\s+(?:copyright\b|\(c\)|©)`)

	// A token, after stripping punctuation around it, that is a copyright
	// mark.
	markToken  = regexp.MustCompile(`(?i)^(copyright|©|\(c\)|copyright©)$`)
	emailOrURL = regexp.MustCompile(`(?i)@|://|^www\.|^[a-z0-9-]+(\.[a-z0-9-]+)*\.(com|org|net|io|dev|edu|gov|name|me|info|co|uk|de|fr|jp|cn|ru|nl|ch|se|eu|us|ca|au|in|lt)(/\S*)?$`)
)

// connectorWords may appear in lower case in a holder's name without
// naming anyone: "the", "of", "and", name particles such as "van" and
// "de", "et al.", and the end of a year range ("2014-present").
var connectorWords = setOf("the", "of", "and", "or", "&", "by", "and/or", "its", "their",
	"de", "del", "della", "der", "den", "des", "van", "von", "du", "la", "le", "da", "di",
	"dos", "das", "y", "e", "et", "al", "present", "now", "since")

// roleWords name a group of holders in lower case: "The Go authors",
// "the go-yaml Project contributors", "Oracle and/or its affiliates".
var roleWords = setOf("author", "authors", "contributor", "contributors", "developer", "developers",
	"others", "project", "team", "maintainer", "maintainers", "holder", "holders", "owner", "owners",
	"copyright", "affiliates", "subsidiaries", "community", "foundation", "inc", "llc", "ltd",
	"corp", "co", "gmbh", "library")

// abbreviations end with a period without ending a sentence: "Acme Inc.",
// "Foo Bros.", "et al.".
var abbreviations = setOf("inc", "ltd", "co", "corp", "llc", "l.l.c", "jr", "sr", "bros", "st",
	"gmbh", "ag", "plc", "pty", "pte", "s.a", "n.v", "b.v", "e.v", "al", "ltda", "s.r.l", "s.l",
	"a.s", "oy", "ab", "k.k", "dr", "mr", "ms", "mrs", "prof", "u.s", "s.p.a")

func setOf(words ...string) map[string]bool {
	m := map[string]bool{}
	for _, w := range words {
		m[w] = true
	}
	return m
}

// isCopyrightLine reports whether a line is only a copyright statement or
// "All rights reserved", with nothing else in it.
func isCopyrightLine(line string) bool {
	if reservedLine.MatchString(line) {
		return true
	}
	loc := copyrightStart.FindStringIndex(line)
	return loc != nil && copyrightBody(line[loc[1]:])
}

// copyrightBody reports whether s, the part of a copyright statement after
// its mark, holds only years, dates, holders, emails, URLs, "All rights
// reserved" and further statements.
func copyrightBody(s string) bool {
	return holderTokens(holderFields(s))
}

// isName reports whether s is only a name or a list of names, such as
// "Google LLC", "the copyright holder", "THE AUTHORS OR COPYRIGHT HOLDERS"
// or "Facebook, nor Meta". It may end a sentence, but not start another.
func isName(s string) bool {
	f := holderFields(s)
	if len(f) == 0 {
		return false
	}
	return holderTokens(f)
}

var (
	// A placeholder for a name or year in a template, as in Apache-2.0's
	// "[yyyy] [name of copyright owner]" or MIT's "[year] [fullname]" and
	// "<year> <copyright holders>". It holds only words that name a field.
	placeholder = regexp.MustCompile(`(?i)(?:\[+` + fieldWords + `\]+|\{+` + fieldWords + `\}+|<+` + fieldWords + `>+)`)
	// Addresses in angle brackets, written out or not, with nothing else in
	// the brackets: "<a@b.c>", "<https://a.b>", "<a at b dot com>".
	angleAddress = regexp.MustCompile(`(?i)<\s*` + address + `(?:\s*[,;]\s*` + address + `)*\s*>`)
	// An HTML tag, with only attributes that show no text.
	htmlMarkup = regexp.MustCompile(`(?i)</?(?:a|b|i|u|p|em|strong|br|hr|h[1-6]|div|span|pre|code|tt|font|center|small|big|sup|sub|blockquote|ul|ol|li|dl|dt|dd|table|tbody|thead|tr|td|th|html|head|body|title|img)` +
		`(?:\s+(?:href|src|id|class|name|style|align|rel|target|lang|width|height|border|size|color|face)\s*=\s*(?:"[^"<>]*"|'[^'<>]*'|[^\s"'<>]+))*\s*/?>`)
)

const (
	fieldWords = `\s*(?:(?:yyyy|yy|years?|dates?|names?|full\s?names?|first|last|of|the|your|copyright|owners?|holders?|authors?|organi[sz]ation|company|project|e-?mail|address|url)(?:\(s\))?[\s,/_-]*)+`
	address    = `(?:(?:mailto:)?[^\s<>@,;]+@[^\s<>@,;]+|(?:https?://|www\.)[^\s<>]+|[a-z0-9-]+(?:\.[a-z0-9-]+)*\.[a-z]{2,}(?:/[^\s<>]*)?|[^\s<>]+\s+[\[(]?at[\])]?\s+[^\s<>]+(?:\s+[\[(]?dot[\])]?\s+[^\s<>]+)+|[^\s<>]+\s+[\[(]?at[\])]?\s+[^\s<>]+\.[a-z]{2,})`
)

// isMarkup reports whether s, text in angle brackets, is only an HTML tag, a
// template field or an address.
func isMarkup(s string) bool {
	s = htmlMarkup.ReplaceAllString(s, "")
	s = placeholder.ReplaceAllString(s, "")
	s = angleAddress.ReplaceAllString(s, "")
	return strings.TrimSpace(s) == ""
}

// holderFields splits s into words, with HTML tags dropped, each template
// field read as a name and each address in angle brackets as an email. Any
// other text in brackets is read as words like the rest.
func holderFields(s string) []string {
	s = htmlMarkup.ReplaceAllString(s, " ")
	s = placeholder.ReplaceAllString(s, " Placeholder ")
	s = angleAddress.ReplaceAllString(s, " <a@b> ")
	return strings.Fields(s)
}

// holderTokens checks the words of a copyright statement's body or of a
// name. A name word is capitalized, has a capital letter or a digit in it,
// is in a script without case, is an email or URL, or is a connector or
// role word. Each holder may also have one other lower-case word ("Go kit",
// "the gopsutil authors", or a user name such as "mochi-co"). Holders are
// separated by a comma, "/", "dba" or an opening parenthesis. After a holder
// with only that lower-case word, the next holder may not have one. After a
// company suffix ("Inc.", "LLC") only a separator, "and", "or", another
// suffix ("Pty Ltd") or the end of the statement may follow, even after a
// dash or a year. A word or address that ends a sentence, with a period that
// does not end an abbreviation or an initial, or with ";", ":", "!" or "?",
// ends the statement: after it only "All rights reserved", an email or
// URL, or a new statement may follow. A copyright mark starts a new
// statement, with a holder of its own; in a name, as in "the name of Google
// LLC, Copyright 2024 Acme", the statement is part of the name.
func holderTokens(tokens []string) bool {
	// named is whether the current holder has a name word or an address, and
	// started whether the statement has had any holder.
	loose, named, started, ended, suffix := false, false, false, false, false
	// next starts another holder after a separator.
	next := func() {
		if named {
			loose = false
		}
		named, suffix = false, false
	}
	for i := 0; i < len(tokens); i++ {
		if n := rightsReserved(tokens[i:]); n > 0 {
			i += n - 1
			ended = true
			continue
		}
		raw := tokens[i]
		core, end := trimToken(raw)
		if markToken.MatchString(core) || markToken.MatchString(raw) || strings.EqualFold(raw, "(c)") {
			loose, named, started, ended, suffix = false, false, false, false, false
			continue
		}
		if core == "" {
			if strings.ContainsAny(raw, ",/") {
				next()
			}
			if started && strings.ContainsAny(raw, ".;:!?") {
				ended = true
			}
			continue
		}
		if emailOrURL.MatchString(core) {
			named, started = true, true
			if strings.Contains(end, ",") {
				next()
			}
			if endsSentence(core, end) {
				ended = true
			}
			continue
		}
		if ended {
			return false
		}
		lower := strings.ToLower(core)
		separator := strings.HasPrefix(raw, "(") || lower == "dba"
		letters := strings.ContainsFunc(core, unicode.IsLetter)
		if separator {
			next()
		} else if suffix && letters && lower != "and" && lower != "or" && lower != "&" && !companySuffixes[lower] {
			return false
		}
		if letters || lower == "&" {
			suffix, started = false, true
		}
		switch {
		case !letters:
			// A year, a range of years, a date or a dash.
		case connectorWords[lower], lower == "dba":
		case isNameWord(core), roleWords[lower], companySuffixes[lower]:
			named = true
		case !loose:
			loose = true
		default:
			return false
		}
		if companySuffixes[lower] {
			suffix = true
		}
		if strings.ContainsAny(end, ",") || strings.HasSuffix(core, "/") {
			next()
		}
		if endsSentence(core, end) {
			ended = true
		}
	}
	return true
}

// companySuffixes end a company's name.
var companySuffixes = setOf("inc", "llc", "l.l.c", "ltd", "limited", "gmbh", "corp", "corporation",
	"co", "ag", "plc", "s.r.o", "s.a", "n.v", "b.v", "s.r.l", "oy", "ab", "pty", "pte")

// rightsReserved returns how many tokens "All rights reserved" takes at the
// start of tokens, or 0.
func rightsReserved(tokens []string) int {
	if len(tokens) < 3 {
		return 0
	}
	for i, w := range []string{"all", "rights", "reserved"} {
		core, _ := trimToken(tokens[i])
		if !strings.EqualFold(core, w) {
			return 0
		}
	}
	return 3
}

// trimToken strips the punctuation around a token and returns the token
// and the punctuation that followed it.
func trimToken(raw string) (core, end string) {
	core = strings.TrimLeft(raw, "([{<\"'`“‘*•#")
	trimmed := strings.TrimRight(core, ")]}>\"'`”’,;:.!?")
	end = core[len(trimmed):]
	core = strings.TrimSuffix(trimmed, "(s")
	core = strings.TrimSuffix(core, "(S")
	return core, end
}

// isNameWord reports whether w reads as part of a proper name: it has a
// capital letter or a digit, or its letters have no case (as in Chinese or
// Japanese).
func isNameWord(w string) bool {
	cased := false
	for _, r := range w {
		switch {
		case unicode.IsUpper(r), unicode.IsTitle(r), unicode.IsDigit(r):
			return true
		case unicode.IsLower(r):
			cased = true
		}
	}
	return !cased && strings.ContainsFunc(w, unicode.IsLetter)
}

// endsSentence reports whether a word followed by end finishes a sentence.
func endsSentence(core, end string) bool {
	if strings.ContainsAny(end, ";:!?") {
		return true
	}
	if !strings.Contains(end, ".") {
		return false
	}
	lower := strings.ToLower(core)
	if abbreviations[lower] {
		return false
	}
	// An initial, as in "Gregory J. Oschwald".
	if r := []rune(core); len(r) == 1 && unicode.IsLetter(r[0]) {
		return false
	}
	return true
}

// blankQualifiers returns data with each qualifier before a copyright mark
// ("Modified work Copyright") replaced by spaces of the same length.
func blankQualifiers(data []byte) []byte {
	locs := statementQualifier.FindAllIndex(data, -1)
	if locs == nil {
		return data
	}
	data = append([]byte(nil), data...)
	for _, loc := range locs {
		mark := copyrightMark.FindIndex(data[loc[0]:loc[1]])
		for i := loc[0]; i < loc[0]+mark[0]; i++ {
			data[i] = ' '
		}
	}
	return data
}

var copyrightMark = regexp.MustCompile(`(?i)(copyright\b|\(c\)|©)$`)
