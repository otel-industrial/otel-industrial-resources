package main

import (
	"container/heap"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/google/licensecheck"
)

// licensecheck reports a match only as the span of text it covers
// (Match.Start, Match.End). Its license patterns (LREs) have wildcard
// slots, __N__, that match any N words or fewer, and the words a slot
// matched count as matched. To see what each slot holds, align matches
// each match's words against its license's pattern again, here: every word
// is a word of the pattern, in a slot, before or after the pattern, or
// extra. slotRules then says what each slot may hold.

// lreWord is a word of a text as licensecheck reads it, with its offsets in
// the text: lower case, "(c)", "©" and "&copy;" read as "copyright", and the
// few rewrites licensecheck makes ("this" reads as "the").
type lreWord struct {
	w      string
	lo, hi int
}

var lreRewrite = map[string]string{
	"https": "http", "are": "is", "them": "it", "they": "it",
	"these": "the", "this": "the", "those": "the", "copies": "copy",
}

var (
	htmlEntity = regexp.MustCompile(`^&(#[0-9]+|#x[0-9a-fA-F]+|[a-zA-Z][a-zA-Z0-9]*);`)
	htmlTag    = regexp.MustCompile(`^</?[A-Za-z][^<>@\n]*>`)
	mdAnchor   = regexp.MustCompile(`^\{#[^}\s]*\}`)
	mdLink     = regexp.MustCompile(`^\]\((https?://|mailto:|file:|#)[^\s)]*\)`)
)

// foldWord lower-cases w and drops accents, as licensecheck does.
func foldWord(w string) string {
	var b strings.Builder
	for _, r := range w {
		switch r {
		case 'á', 'à', 'Á', 'À':
			r = 'a'
		case 'é', 'è', 'É', 'È':
			r = 'e'
		case 'í', 'ì', 'Í', 'Ì':
			r = 'i'
		case 'ó', 'ò', 'Ó', 'Ò':
			r = 'o'
		case 'ú', 'ù', 'Ú', 'Ù':
			r = 'u'
		}
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// lreSplit splits text into words the way licensecheck does. Where it reads
// a text differently, the alignment has extra words, which are checked like
// unmatched text: the difference fails safe. tags holds where the text in
// angle brackets that it skips as HTML tags starts and ends.
func lreSplit(text string) (out []lreWord, tags [][2]int) {
	add := func(t lreWord) {
		// "Copyright ©" is one word.
		if t.w == "copyright" && len(out) > 0 && out[len(out)-1].w == "copyright" {
			return
		}
		out = append(out, t)
	}
	for i := 0; i < len(text); {
		t := text[i:]
		skip := 0
		switch t[0] {
		case '<':
			if loc := htmlTag.FindStringIndex(t); loc != nil && !strings.Contains(t[:loc[1]], "://") {
				skip = loc[1]
				tags = append(tags, [2]int{i, i + skip})
			}
		case '{':
			if loc := mdAnchor.FindStringIndex(t); loc != nil {
				skip = loc[1]
			}
		case '&':
			if loc := htmlEntity.FindStringIndex(t); loc != nil {
				if t[:loc[1]] == "&copy;" {
					add(lreWord{"copyright", i, i + loc[1]})
				}
				skip = loc[1]
			}
		case ']':
			if loc := mdLink.FindStringIndex(t); loc != nil {
				skip = loc[1]
			}
		}
		if skip > 0 {
			i += skip
			continue
		}
		r, size := utf8.DecodeRuneInString(t)
		if r == '©' {
			add(lreWord{"copyright", i, i + size})
			i += size
			continue
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			i += size
			continue
		}
		j := i + size
		for j < len(text) {
			r, s := utf8.DecodeRuneInString(text[j:])
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.Is(unicode.Mn, r) {
				break
			}
			j += s
		}
		w, lo, hi := foldWord(text[i:j]), i, j
		if strings.HasPrefix(text[j:], "(s)") {
			w += "s"
			hi += 3
		}
		if w == "c" && lo > 0 && text[lo-1] == '(' && hi < len(text) && text[hi] == ')' {
			w, lo, hi = "copyright", lo-1, hi+1
		}
		if x, ok := lreRewrite[w]; ok {
			w = x
		}
		add(lreWord{w, lo, hi})
		i = hi
	}
	return out, tags
}

// A pattern is a license pattern compiled to states whose edges all point
// to later states: LREs have no repetition.
type pattern struct {
	states []pstate
	final  int
	slots  []slotInfo
}

type pstate struct {
	kind  byte // stEps, stWord or stAny
	w     string
	next  []int
	slot  int  // stAny: which slot
	first bool // stAny: the slot's first word
}

const (
	stEps byte = iota
	stWord
	stAny
)

// slotInfo is a wildcard slot: its size, and up to six pattern words before
// it, which name it in slotRules.
type slotInfo struct {
	n      int
	before string
}

// lreToken splits an LRE into comments, operators, wildcards and text.
var lreToken = regexp.MustCompile(`(?s)//\*\*.*?\*\*//|\(\(|\)\)\?\?|\)\)|\|\||__[0-9]+__|[^\s(|)_/]+|.`)

type lnode struct {
	op   byte // 'w' words, 'c' concatenation, 'a' alternation, 'q' optional, '*' slot
	w    []string
	n    int
	subs []*lnode
}

// parseLRE parses licensecheck's pattern syntax: words, __N__, (( a || b )),
// (( a ))?? and //** comments **//.
func parseLRE(s string) (*lnode, error) {
	toks := lreToken.FindAllString(s, -1)
	pos := 0
	var alt func() (*lnode, error)
	seq := func() (*lnode, error) {
		n := &lnode{op: 'c'}
		for pos < len(toks) {
			t := toks[pos]
			switch {
			case strings.HasPrefix(t, "//**"):
				pos++
			case t == "||" || t == "))" || t == "))??":
				return n, nil
			case t == "((":
				pos++
				g, err := alt()
				if err != nil {
					return nil, err
				}
				if pos >= len(toks) {
					return nil, fmt.Errorf("unclosed ((")
				}
				if toks[pos] == "))??" {
					g = &lnode{op: 'q', subs: []*lnode{g}}
				}
				pos++
				n.subs = append(n.subs, g)
			case len(t) > 4 && strings.HasPrefix(t, "__") && strings.HasSuffix(t, "__"):
				k, err := strconv.Atoi(t[2 : len(t)-2])
				if err != nil {
					return nil, err
				}
				n.subs = append(n.subs, &lnode{op: '*', n: k})
				pos++
			default:
				var ws []string
				split, _ := lreSplit(t)
				for _, w := range split {
					ws = append(ws, w.w)
				}
				if len(ws) > 0 {
					n.subs = append(n.subs, &lnode{op: 'w', w: ws})
				}
				pos++
			}
		}
		return n, nil
	}
	alt = func() (*lnode, error) {
		n := &lnode{op: 'a'}
		for {
			s, err := seq()
			if err != nil {
				return nil, err
			}
			n.subs = append(n.subs, s)
			if pos < len(toks) && toks[pos] == "||" {
				pos++
				continue
			}
			return n, nil
		}
	}
	root, err := seq()
	if err != nil {
		return nil, err
	}
	if pos != len(toks) {
		return nil, fmt.Errorf("unexpected %q", toks[pos])
	}
	return root, nil
}

// compile adds n's states to p and returns n's first state and the states
// whose next state is whatever follows n. before holds the pattern words
// before n.
func (p *pattern) compile(n *lnode, before *[]string) (entry int, open []int) {
	add := func(s pstate) int {
		p.states = append(p.states, s)
		return len(p.states) - 1
	}
	link := func(from []int, to int) {
		for _, s := range from {
			p.states[s].next = append(p.states[s].next, to)
		}
	}
	switch n.op {
	case 'w':
		entry = len(p.states)
		for i, w := range n.w {
			s := add(pstate{kind: stWord, w: w})
			if i > 0 {
				link([]int{s - 1}, s)
			}
			*before = append(*before, w)
		}
		return entry, []int{len(p.states) - 1}
	case 'c':
		entry = add(pstate{kind: stEps})
		open = []int{entry}
		for _, sub := range n.subs {
			e, o := p.compile(sub, before)
			link(open, e)
			open = o
		}
		return entry, open
	case 'a':
		entry = add(pstate{kind: stEps})
		start := len(*before)
		for _, sub := range n.subs {
			*before = (*before)[:start]
			e, o := p.compile(sub, before)
			link([]int{entry}, e)
			open = append(open, o...)
		}
		return entry, open
	case 'q':
		entry = add(pstate{kind: stEps})
		e, o := p.compile(n.subs[0], before)
		link([]int{entry}, e)
		return entry, append(o, entry)
	case '*':
		slot := len(p.slots)
		b := *before
		if len(b) > 6 {
			b = b[len(b)-6:]
		}
		p.slots = append(p.slots, slotInfo{n: n.n, before: strings.Join(b, " ")})
		// The slot is n states that each take a word, and the pattern may
		// go on after any of them.
		entry = add(pstate{kind: stEps})
		open = []int{entry}
		prev := entry
		for k := 0; k < n.n; k++ {
			a := add(pstate{kind: stAny, slot: slot, first: k == 0})
			link([]int{prev}, a)
			j := add(pstate{kind: stEps})
			link([]int{a}, j)
			open = append(open, j)
			prev = j
		}
		return entry, open
	}
	panic("unknown LRE node")
}

func compilePattern(lre string) (*pattern, error) {
	root, err := parseLRE(lre)
	if err != nil {
		return nil, err
	}
	p := &pattern{}
	var before []string
	_, open := p.compile(root, &before)
	p.final = len(p.states)
	p.states = append(p.states, pstate{kind: stEps})
	for _, s := range open {
		p.states[s].next = append(p.states[s].next, p.final)
	}
	return p, nil
}

var (
	patterns     map[string][]*pattern
	patternsOnce sync.Once
	patternsErr  error
)

// patternsFor returns the compiled patterns of a license ID.
func patternsFor(id string) ([]*pattern, error) {
	patternsOnce.Do(func() {
		patterns = map[string][]*pattern{}
		for _, l := range licensecheck.BuiltinLicenses() {
			if l.LRE == "" {
				continue
			}
			p, err := compilePattern(l.LRE)
			if err != nil {
				patternsErr = fmt.Errorf("license pattern %s: %v", l.ID, err)
				return
			}
			patterns[l.ID] = append(patterns[l.ID], p)
		}
	})
	return patterns[id], patternsErr
}

// What an alignment says a word of a match is.
const (
	roleLicense byte = iota // a word of the pattern
	rolePrefix              // before the pattern starts
	roleSlot                // in a wildcard slot
	roleExtra               // not in the pattern, or in place of a pattern word
	roleSuffix              // after the pattern ends
)

type wordRole struct {
	role byte
	slot int
}

// The alignment is the one with the lowest cost. A word in a slot or
// before or after the pattern costs costSlot, and using a slot at all
// costs costOpen more, so a word the pattern has is matched as a word of the
// pattern rather than taken by a slot. Words the pattern does not account
// for, and pattern words the text lacks, cost costExtra. licensecheck's own
// spelling tolerance (one letter added, dropped or changed in a word of
// four letters or more, and a word split in two) costs nothing.
const (
	costSlot  = 1
	costOpen  = 2
	costExtra = 4
	// beam drops states that cost this much more than the cheapest one at
	// the same word, which keeps the alignment's time linear in the
	// match's length. Dropping a state can only make an alignment cost
	// more, with more extra words, which fails safe.
	beam = 24
)

const (
	opStart byte = iota + 1
	opEps
	opWord
	opJoin
	opAny
	opIns
	opSub
	opDel
)

// canMisspell reports whether licensecheck accepts have for want: one byte
// added, dropped or changed, in words of four bytes or more, or "c" for
// "copyright".
func canMisspell(want, have string) bool {
	if len(want)-1 <= len(have) && len(have) <= len(want)+1 && (len(have) >= 4 || len(want) >= 4) {
		i := 0
		for i < len(have) && i < len(want) && want[i] == have[i] {
			i++
		}
		j := 0
		for j < len(have) && j < len(want) && want[len(want)-1-j] == have[len(have)-1-j] {
			j++
		}
		if i+j >= len(want)-1 && i+j >= len(have)-1 {
			return true
		}
	}
	return (want == "c" || want == "copyright") && (have == "c" || have == "copyright")
}

// alignWork counts the pattern states align visits, for a test of how its
// time grows.
var alignWork atomic.Int64

type step struct {
	from int32
	op   byte
}

type stateHeap []int32

func (h stateHeap) Len() int           { return len(h) }
func (h stateHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h stateHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *stateHeap) Push(x any)        { *h = append(*h, x.(int32)) }
func (h *stateHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

// align returns the role of each word in the lowest-cost alignment of words
// to p, and its cost.
func (p *pattern) align(words []lreWord) ([]wordRole, int) {
	T := len(words)
	costs := make([]map[int32]int32, T+1)
	steps := make([]map[int32]step, T+1)
	for i := range costs {
		costs[i] = map[int32]int32{}
		steps[i] = map[int32]step{}
	}
	relax := func(i int, s int32, c int32, op byte, from int32) bool {
		if old, ok := costs[i][s]; ok && old <= c {
			return false
		}
		costs[i][s] = c
		steps[i][s] = step{from, op}
		return true
	}
	const inf = int32(1 << 30)
	best, bestEnd := inf, 0
	for i := 0; i <= T; i++ {
		// The pattern may start after i words of text before it.
		relax(i, 0, int32(i*costSlot), opStart, -1)
		low := inf
		h := make(stateHeap, 0, len(costs[i]))
		for s, c := range costs[i] {
			low = min(low, c)
			h = append(h, s)
		}
		heap.Init(&h)
		done := map[int32]bool{}
		for h.Len() > 0 {
			s := heap.Pop(&h).(int32)
			c := costs[i][s]
			if done[s] || c > low+beam {
				continue
			}
			done[s] = true
			alignWork.Add(1)
			st := &p.states[s]
			if int(s) == p.final {
				if total := c + int32((T-i)*costSlot); total < best {
					best, bestEnd = total, i
				}
			}
			if i < T {
				relax(i+1, s, c+costExtra, opIns, s)
			}
			switch st.kind {
			case stEps:
				for _, n := range st.next {
					if relax(i, int32(n), c, opEps, s) {
						heap.Push(&h, int32(n))
					}
				}
			case stAny:
				if i < T {
					cost := c + costSlot
					if st.first {
						cost += costOpen
					}
					relax(i+1, int32(st.next[0]), cost, opAny, s)
				}
			case stWord:
				n := int32(st.next[0])
				if relax(i, n, c+costExtra, opDel, s) {
					heap.Push(&h, n)
				}
				if i < T {
					if w := words[i].w; w == st.w || canMisspell(st.w, w) {
						relax(i+1, n, c, opWord, s)
					} else {
						relax(i+1, n, c+costExtra, opSub, s)
					}
					if i+1 < T && words[i].w+words[i+1].w == st.w {
						relax(i+2, n, c, opJoin, s)
					}
				}
			}
		}
	}
	roles := make([]wordRole, T)
	if best == inf {
		// No alignment within the beam: every word is extra, which fails
		// safe.
		for i := range roles {
			roles[i] = wordRole{role: roleExtra}
		}
		return roles, int(inf)
	}
	for i := bestEnd; i < T; i++ {
		roles[i] = wordRole{role: roleSuffix}
	}
	i, s := bestEnd, int32(p.final)
	for {
		st := steps[i][s]
		switch st.op {
		case opStart:
			for j := 0; j < i; j++ {
				roles[j] = wordRole{role: rolePrefix}
			}
			return roles, int(best)
		case opWord:
			i--
		case opJoin:
			i -= 2
		case opSub, opIns:
			i--
			roles[i] = wordRole{role: roleExtra}
		case opAny:
			i--
			roles[i] = wordRole{role: roleSlot, slot: p.states[st.from].slot}
		case opEps, opDel:
		default:
			panic("thirdpartynotices: broken alignment")
		}
		s = st.from
	}
}

// A span is a run of words of a match with the same role: its text, and
// for a slot, the slot.
type span struct {
	role byte
	slot slotInfo
	text string
}

// spans aligns match m of data with the patterns of its license and returns
// the runs of words that are not words of the pattern, and the text in angle
// brackets outside them that licensecheck skipped as an HTML tag but that is
// not one (isMarkup). ok is false if the match is a license's URL or
// licensecheck has no pattern for the license.
func spans(data []byte, m licensecheck.Match) (out []span, ok bool, err error) {
	if m.IsURL {
		// A license's URL, which has no slots.
		return nil, false, nil
	}
	ps, err := patternsFor(m.ID)
	if err != nil || len(ps) == 0 {
		return nil, false, err
	}
	words, tags := lreSplit(string(data[m.Start:m.End]))
	covered := make([]bool, len(tags))
	var roles []wordRole
	var bp *pattern
	bestCost := 0
	for _, p := range ps {
		r, c := p.align(words)
		if bp == nil || c < bestCost {
			roles, bp, bestCost = r, p, c
		}
	}
	for i := 0; i < len(words); {
		j := i
		for j < len(words) && roles[j] == roles[i] {
			j++
		}
		if r := roles[i]; r.role != roleLicense {
			// The span's text runs from the space before its first word to
			// the space after its last, so it keeps the punctuation around
			// them: "(mochi-co)", "Acme Inc.".
			lo, hi := m.Start+words[i].lo, m.Start+words[j-1].hi
			for lo > 0 && !unicode.IsSpace(rune(data[lo-1])) && (i == 0 || lo > m.Start+words[i-1].hi) {
				lo--
			}
			for hi < len(data) && !unicode.IsSpace(rune(data[hi])) && (j == len(words) || hi < m.Start+words[j].lo) {
				hi++
			}
			for k, t := range tags {
				if m.Start+t[0] >= lo && m.Start+t[1] <= hi {
					covered[k] = true
				}
			}
			sp := span{role: r.role, text: strings.TrimSpace(htmlMarkup.ReplaceAllString(string(data[lo:hi]), " "))}
			if r.role == roleSlot {
				sp.slot = bp.slots[r.slot]
			}
			out = append(out, sp)
		}
		i = j
	}
	for k, t := range tags {
		if s := string(data[m.Start+t[0] : m.Start+t[1]]); !covered[k] && !isMarkup(s) {
			out = append(out, span{role: roleExtra, text: s})
		}
	}
	return out, true, nil
}
