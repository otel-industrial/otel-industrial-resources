package main

import (
	"regexp"
	"strings"
)

// slotRules says what each wildcard slot of the allowed licenses' patterns
// may hold, by the pattern words before the slot (slotInfo.before). A slot
// with no rule (see slotRule) may hold only a list marker or text that
// passes as unmatched text would. TestSlotRulesCoverAllowedLicenses checks that every slot of
// every license on the allow-list, or allowed by an exception, has a rule.
var slotRules = map[string]func(string) bool{
	// A copyright statement's body, after the pattern's "Copyright":
	// Apache-2.0's appendix, ISC, OpenSSL, PSF, PostgreSQL, X11 and Zlib.
	"identification within third party archives copyright": copyrightBody,
	"isc license copyright":                                copyrightBody,
	"openssl license copyright":                            copyrightBody,
	"cryptsoft com original ssleay license copyright":      copyrightBody,
	"of copyright i e copyright c":                         copyrightBody,
	"postgres then as postgres95 portions copyright":       copyrightBody,
	"x11 license copyright":                                copyrightBody,
	"zlib license copyright":                               copyrightBody,

	// Who disclaims, is not liable, or gives permission: "THE AUTHORS OR
	// COPYRIGHT HOLDERS", "THE COPYRIGHT HOLDER OR CONTRIBUTORS", "THE
	// UNIVERSITY OF CALIFORNIA".
	"and noninfringement in no event will":           isParty,
	"particular purpose in no event shall":           isParty,
	"distribution disclaimer in no event shall":      isParty,
	"from disclaimer in no event shall":              isParty,
	"all copy in no event shall":                     isParty,
	"and fitness in no event shall":                  isParty,
	"work and documentation is provided by":          isParty,
	"software and its documentation even if":         isParty,
	"of the possibility of such damage":              isParty,
	"provided hereunder is provided as is":           isParty,
	"software is provided as is and":                 isParty,
	"on an as is basis and":                          isParty,
	"without specific prior written permission from": isParty,

	// What the license covers: MIT's "a copy of this software", Apache's
	// "you may not use this file".
	"any person obtaining a copy of": objectPhrase.MatchString,
	"license and you may not use":    objectPhrase.MatchString,
	"the program is licenses the":    objectWord.MatchString,
	// A variant of Apache-2.0's header: "As well as the file <name>".
	"file as well as the file": isName,
	// BSD's "Redistribution and use of this software in source and binary
	// forms of the Foo library".
	"redistribution and use of":     func(s string) bool { return objectPhrase.MatchString(s) || isName(s) },
	"in source and binary forms of": func(s string) bool { return objectPhrase.MatchString(s) || isName(s) },

	// List markers: "1.", "(a)", "*".
	"conditions is met bsd style license":   listMarker.MatchString,
	"follows in the position and unchanged": listMarker.MatchString,
	"do so subject to all conditions":       listMarker.MatchString,
	// Before BSD's third clause, which may also start "Neither", "None"
	// or "My name": the slot can take that first word.
	"other materials provided with the distribution": func(s string) bool {
		return listMarker.MatchString(s) || clauseStart.MatchString(s)
	},

	// BSD's third clause: "Neither the name of <names> nor the names of
	// its contributors may be used to endorse".
	"provided with the distribution the name": isNameClause,
}

var (
	objectPhrase = regexp.MustCompile(`(?i)^(this|the|these)\s+(software|source\s+code|code|library|program|work|files?|package|product|project)$`)
	objectWord   = regexp.MustCompile(`(?i)^(files?|software|work|program|product)$`)
	listMarker   = regexp.MustCompile(`^[\p{P}\p{S}\s]*([0-9]{1,2}|[a-zA-Z]|[ivxIVX]{1,4})?[\p{P}\p{S}\s]*$`)
	clauseStart  = regexp.MustCompile(`(?i)^[\p{P}\p{S}\s]*([0-9]{1,2}|[a-zA-Z]|[ivxIVX]{1,4})?[\p{P}\p{S}\s]*(neither|none|my)$`)
	// BSD's name clause, around the names: "(the) name(s) of" before them,
	// and "nor the names of its contributors" and "may (not) be" after.
	nameClause = regexp.MustCompile(`(?is)^(?:(?:the\s+)?names?\s+)?(?:of\s+)?(.*?)(?:,?\s+(?:nor|or)\s+(?:the\s+)?names?\s+of\s+(?:its|any|the|their|other)?\s*(?:authors\s+and\s+)?contributors)?,?\s+(?:(?:may|can|shall|will)(?:\s+not)?|cannot)\s+be$`)
	// Names in a list: "Facebook, nor Meta", "Andreas Krennmair, Google".
	nameList = regexp.MustCompile(`(?i),?\s+nor\s+|,\s*`)
	// Comment markers a license copied from source code keeps: "#", "//",
	// ">".
	commentMarker = regexp.MustCompile(`(^|\s)(#+|//+|>+|\*+)(\s|$)`)
)

// slotRule returns the rule for a slot, or nil. A slot right after the
// pattern's "copyright" holds a copyright statement's body, in any license.
func slotRule(s slotInfo) func(string) bool {
	if rule := slotRules[s.before]; rule != nil {
		return rule
	}
	if s.before == "copyright" || strings.HasSuffix(s.before, " copyright") {
		return copyrightBody
	}
	return nil
}

// isParty reports whether s names who a clause is about: one or more
// names, such as "THE AUTHORS OR COPYRIGHT HOLDERS".
func isParty(s string) bool {
	return isName(stripComments(s))
}

// isNameClause reports whether s is the part of BSD's third clause that the
// pattern leaves to a slot, and names only names in it.
func isNameClause(s string) bool {
	m := nameClause.FindStringSubmatch(strings.Join(strings.Fields(stripComments(s)), " "))
	if m == nil {
		return false
	}
	for _, name := range nameList.Split(m[1], -1) {
		if !isName(name) {
			return false
		}
	}
	return true
}

func stripComments(s string) string {
	for {
		t := commentMarker.ReplaceAllString(s, " ")
		if t == s {
			return s
		}
		s = t
	}
}
