package pirn

// Replay survives a page that changed a little (roadmap 12.2). A replay
// (replay.go) does a recorded action only on exactly the recorded page.
// This file says where a page really differs (the shortest edit script,
// sley.Diff), and, for a step whose program says :replay "tolerant", lets
// an action run on a page that changed somewhere else. It is fixed rules
// and plain arithmetic on the page's outline: no model, and nothing a
// page's own script answers decides in the page's favour.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/heedle-ai/sley"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// MaxDiffLines bounds the changed lines a reason names: the first few
	// of the edit script, each cut at MaxDiffLine bytes, and a count of the
	// rest.
	MaxDiffLines = 6
	MaxDiffLine  = 200
	// ReplayTolerant is the value of :replay that lets a replay act on a
	// page that changed somewhere else. Exact ("on") is the default.
	ReplayTolerant = "tolerant"
	// MaxRegion bounds the text a script step keeps of one form or region;
	// a step's regions together keep at most MaxOutline. A region past
	// either is kept as its SHA-256 alone, which still matches it.
	MaxRegion = 4 << 10
)

// difference says where page differs from want, the outline a script step
// kept: the first lines of the shortest edit script between them
// (sley.Diff), so one inserted line reads as one inserted line, not as
// every later line having changed. A step keeps at most MaxOutline of its
// outline: then only that much of each page is compared, and a change
// that reaches the cut isn't named, since the cut can't be told from a
// change. When the two are too big for Diff (sley.ErrTooBig) it says what
// firstDifference said before roadmap 12.2: the first line that isn't the
// same.
func difference(want, page string) string {
	said, err := edits(want, page)
	if err != nil {
		return firstDifference(want, page)
	}
	return said
}

// edits is difference, or sley.ErrTooBig when the two are too big for an
// edit script.
func edits(want, page string) (string, error) {
	if want == "" {
		return "the script kept only the page's SHA-256, not its text, so it can't say where", nil
	}
	w, p := strings.Split(want, "\n"), strings.Split(page, "\n")
	// clip keeps the first MaxOutline bytes on a UTF-8 boundary, so a kept
	// text within four bytes of it was cut: its last line may be part of a
	// line, and the page past it is unknown.
	cut := len(want) > MaxOutline-4
	if cut {
		p = strings.Split(clip(page, len(want)), "\n")
		w, p = w[:len(w)-1], p[:len(p)-1]
	}
	edits, err := sley.Diff(w, p)
	if err != nil {
		return "", err
	}
	show := func(s string) string { return fmt.Sprintf("%q", clip(strings.TrimSpace(s), MaxDiffLine)) }
	var said []string
	more := 0
	say := func(s string) {
		if len(said) < MaxDiffLines {
			said = append(said, s)
		} else {
			more++
		}
	}
	for i := 0; i < len(edits); {
		if edits[i].Op == sley.Keep {
			i++
			continue
		}
		// One run of changed lines: what went, then what came (Diff's
		// order), read as line for line where both happened.
		var gone, came []string
		j := i
		for ; j < len(edits) && edits[j].Op != sley.Keep; j++ {
			if edits[j].Op == sley.Delete {
				gone = append(gone, w[edits[j].A])
			} else {
				came = append(came, p[edits[j].B])
			}
		}
		i = j
		if cut && j == len(edits) {
			break // it reaches the cut
		}
		for k := 0; k < len(gone) || k < len(came); k++ {
			switch {
			case k < len(gone) && k < len(came) && strings.TrimSpace(gone[k]) == strings.TrimSpace(came[k]):
				say(show(gone[k]) + " is nested differently")
			case k < len(gone) && k < len(came):
				say(show(gone[k]) + " is now " + show(came[k]))
			case k < len(gone):
				say("it no longer has " + show(gone[k]))
			default:
				say("it now has " + show(came[k]))
			}
		}
	}
	if len(said) == 0 {
		return "it differs past the part of the page the script kept", nil
	}
	out := strings.Join(said, "; ")
	if more > 0 {
		out += fmt.Sprintf(" (and %d more lines differ)", more)
	}
	return out, nil
}

// Region is the form or region an element of a script step sat in, as the
// page's outline showed it: the block's lines, from the block's own line
// down, indented from it, without refs and with the person's details as
// placeholders. SHA is the SHA-256 of that text, all of it; Text is the
// text itself when it is small enough to keep (MaxRegion).
type Region struct {
	Text string `json:"text,omitempty"`
	SHA  string `json:"sha256"`
}

// Place is where one target of a script step sat: in which of the step's
// regions, and on which of its lines, from 0.
type Place struct {
	Region int `json:"region"`
	Line   int `json:"line"`
}

// An outline is lines of "- role "name" [state]: text", children indented
// two spaces under their parent (Playwright's aria snapshot, as YAML). A
// key YAML would misread is in single quotes, a text in double quotes.

// indentOf is how far a line of an outline is indented; ok is false for a
// line that names nothing (the fence around a snapshot, say).
func indentOf(line string) (n int, ok bool) {
	for n < len(line) && line[n] == ' ' {
		n++
	}
	return n, strings.HasPrefix(line[n:], "- ")
}

// roleOf is the role a line of an outline starts with: "textbox", "text",
// or "" if it names none (a property, such as "- /url: …").
func roleOf(line string) string {
	n, ok := indentOf(line)
	if !ok {
		return ""
	}
	s := strings.TrimPrefix(line[n+2:], "'")
	i := 0
	for i < len(s) && s[i] >= 'a' && s[i] <= 'z' {
		i++
	}
	if i < len(s) && s[i] != ' ' && s[i] != ':' && s[i] != '\'' {
		return ""
	}
	return s[:i]
}

// formRoles are the blocks an outline itself names as a form: what
// Playwright shows for a form or search with a name of its own, and a
// dialog.
var formRoles = map[string]bool{"form": true, "search": true, "dialog": true, "alertdialog": true}

// fieldRoles are the elements that take a value.
var fieldRoles = map[string]bool{"textbox": true, "searchbox": true, "combobox": true, "listbox": true, "spinbutton": true, "slider": true, "checkbox": true, "radio": true, "switch": true}

// regionOf is the form or region the element on line at of a snapshot
// sits in, as lines[start:end]: the nearest block around it that the
// outline names a form, a search or a dialog; where it names none (a
// <form> without a name of its own is a plain group to Playwright), the
// smallest block around it that holds both a field and a button. ok is
// false when there is neither: the element's region is then the whole
// page, and it can only be replayed on exactly the recorded one.
func regionOf(lines []string, at int) (start, end int, ok bool) {
	d, isNode := indentOf(lines[at])
	if !isNode {
		return 0, 0, false
	}
	// The element's own block, then each block around it, nearest first,
	// counting what each adds.
	s, e := at, at+1
	for e < len(lines) {
		if n, isNode := indentOf(lines[e]); !isNode || n <= d {
			break
		}
		e++
	}
	fields, buttons := 0, 0
	tally := func(from, to int) {
		for _, l := range lines[from:to] {
			switch r := roleOf(l); {
			case fieldRoles[r]:
				fields++
			case r == "button":
				buttons++
			}
		}
	}
	tally(s, e)
	smallest := -1
	var smallestEnd int
	for j := at - 1; j >= 0 && d > 0; j-- {
		n, isNode := indentOf(lines[j])
		if !isNode {
			break
		}
		if n >= d {
			continue
		}
		// lines[j] is the next block around it.
		d = n
		stop := e
		for stop < len(lines) {
			if m, isNode := indentOf(lines[stop]); !isNode || m <= d {
				break
			}
			stop++
		}
		tally(j, s)
		tally(e, stop)
		s, e = j, stop
		if formRoles[roleOf(lines[j])] {
			return s, e, true
		}
		if smallest < 0 && fields > 0 && buttons > 0 {
			smallest, smallestEnd = s, e
		}
	}
	if smallest < 0 {
		return 0, 0, false
	}
	return smallest, smallestEnd, true
}

// regionText is a block of a snapshot as a Region keeps it: indented from
// its own first line, without refs and states that change between
// snapshots, the person's details as placeholders. ok is false if hiding
// a detail joined two lines, so that lines can no longer be counted.
func regionText(block []string, red redactor) (text string, ok bool) {
	base, _ := indentOf(block[0])
	lines := make([]string, len(block))
	for i, l := range block {
		lines[i] = l[min(base, len(l)):]
	}
	text = red.text(outlineOf(strings.Join(lines, "\n")))
	return text, strings.Count(text, "\n") == len(block)-1
}

// lineOfRef is the line of a snapshot that carries ref; ok is false
// unless exactly one does.
func lineOfRef(lines []string, ref string) (at int, ok bool) {
	mark, found := "[ref="+ref+"]", 0
	for i, l := range lines {
		if strings.Contains(l, mark) {
			at, found = i, found+1
		}
	}
	return at, found == 1
}

// targetRefs are the refs an action's input targets, in scriptStep's
// order: its own target, then each field's.
func targetRefs(input []byte) []string {
	var in struct {
		Target any `json:"target"`
		Fields []struct {
			Target any `json:"target"`
		} `json:"fields"`
	}
	var out []string
	if json.Unmarshal(input, &in) != nil {
		return nil
	}
	if ref, ok := in.Target.(string); ok {
		out = append(out, ref)
	}
	for _, f := range in.Fields {
		if ref, ok := f.Target.(string); ok {
			out = append(out, ref)
		}
	}
	return out
}

// tolerant says whether q's replay is a tolerant one: its program says
// :replay "tolerant", and it doesn't send without asking. A step that
// sends without asking has no confirmation for Claude to take over at, so
// it always replays exactly, whatever :replay says.
func tolerant(q ActQuestion) bool { return q.Tolerant && !q.SendFreely }

// near is st, a step about to run on the page snapshot shows, with where
// each element it targets sits: its form or region (regionOf) and its
// line there. A tolerant replay does the step on a page that changed
// only if each element is found in the same place of the same form. A
// step with an element that has no form of its own keeps none, and
// replays only on exactly the recorded page.
func near(st ScriptStep, input []byte, snapshot string, red redactor) ScriptStep {
	refs := targetRefs(input)
	if len(refs) == 0 || len(refs) != len(st.Targets) {
		return st
	}
	lines := strings.Split(snapshot, "\n")
	var regions []Region
	var places []Place
	seen := map[int]int{} // a block's first line: which region it is
	kept := 0
	for _, ref := range refs {
		at, ok := lineOfRef(lines, ref)
		if !ok {
			return st
		}
		s, e, ok := regionOf(lines, at)
		if !ok {
			return st
		}
		r, isSeen := seen[s]
		if !isSeen {
			text, ok := regionText(lines[s:e], red)
			if !ok {
				return st
			}
			region := Region{SHA: sha(text)}
			if len(text) <= MaxRegion && kept+len(text) <= MaxOutline {
				region.Text, kept = text, kept+len(text)
			}
			r = len(regions)
			regions, seen[s] = append(regions, region), r
		}
		places = append(places, Place{Region: r, Line: at - s})
	}
	st.Regions, st.Places = regions, places
	return st
}

// validNear says whether what a step keeps of where its targets sat is
// something a replay can read: nothing at all, or a place for each target
// in one of its regions, each region its SHA-256 and at most MaxRegion of
// text, together at most MaxOutline.
func validNear(st ScriptStep) bool {
	if len(st.Places) == 0 {
		return len(st.Regions) == 0
	}
	if len(st.Places) != len(st.Targets) || len(st.Regions) == 0 || len(st.Regions) > len(st.Places) {
		return false
	}
	kept := 0
	for _, r := range st.Regions {
		if !sha256Hex.MatchString(r.SHA) || len(r.Text) > MaxRegion {
			return false
		}
		kept += len(r.Text)
	}
	for _, p := range st.Places {
		if p.Region < 0 || p.Region >= len(st.Regions) || p.Line < 0 {
			return false
		}
		if t := st.Regions[p.Region].Text; t != "" && p.Line > strings.Count(t, "\n") {
			return false
		}
	}
	return kept <= MaxOutline
}

// fitNear makes room in a result that is over MaxResult by dropping the
// text of the regions its script keeps, oldest step first: each is still
// matched by its SHA-256.
func fitNear(res *ActResult, size func() int) {
	for i := 0; i < len(res.Script) && size() > MaxResult; i++ {
		for j := range res.Script[i].Regions {
			res.Script[i].Regions[j].Text = ""
		}
	}
}

// secretField is a line of an outline naming a field for a password, a
// passcode, a PIN, a one-time or security code, or a card: a tolerant
// replay takes nothing on trust on a page that has one. Playwright reads
// the outline from every frame, another origin's too.
var secretField = regexp.MustCompile(`(?im)^\s*- '?(?:textbox|searchbox|spinbutton|combobox)\b[^\n]*"[^"\n]*(pass ?word|passcode|passphrase|\bpin\b|security (?:code|answer)|one[- ]time|verification code|\botp\b|card ?number|\bcvc\b|\bcvv\b)[^"\n]*"`)

// hasPassword asks the browser whether the page, or a frame or open
// shadow root of it whose document it can see, has a password field,
// whatever its label says. A frame from another origin, which it can't
// see, is left to the outline (secretField).
const hasPassword = `() => { const has = (root) => { if (root.querySelector('input[type="password" i]')) return true; for (const e of root.querySelectorAll("*")) { if (e.shadowRoot && has(e.shadowRoot)) return true; if (e.tagName === "IFRAME" || e.tagName === "FRAME") { let d = null; try { d = e.contentDocument; } catch {} if (d && has(d)) return true; } } return false; }; return has(document) ? "yes" : "no"; }`

// secretive says whether a tolerant replay must take nothing on trust
// here: the page's outline names a field for a password, a code or a
// card, or the browser finds a password field on it, or can't say.
func secretive(ctx context.Context, cs *mcp.ClientSession, snap string) bool {
	if secretField.MatchString(snap) {
		return true
	}
	cctx, cancel := context.WithTimeout(ctx, ActionTimeout)
	defer cancel()
	r, err := cs.CallTool(cctx, &mcp.CallToolParams{Name: "browser_evaluate", Arguments: map[string]any{"function": hasPassword}})
	return err != nil || r.IsError || !strings.HasPrefix(contentText(r.Content), "### Result\n\"no\"\n")
}

// tolerance is what a replay may do on a page that isn't exactly the one
// recorded. Off (the default), nothing: step answers every step as it is.
// On (:replay "tolerant"), an action may run on a page that changed, if
// the change is somewhere else: each element it targets is found by role
// and name as before, on the same line of a form or region that is, line
// for line, the one recorded. It never lets a send through: a
// confirmation, and the action after one, run only on exactly the
// recorded page, and once anything was let through, the next
// confirmation is handed to Claude, who reads the page and tells the
// person afresh what will be sent.
type tolerance struct {
	on      bool
	script  []ScriptStep
	red     redactor
	let     int  // actions that ran on a page that differed
	pending bool // the action about to run is one of them
}

func newTolerance(q ActQuestion, script []ScriptStep, red redactor) *tolerance {
	return &tolerance{on: tolerant(q), script: script, red: red}
}

// step is what a replay does with step i of its script, st, on the page
// snap shows, whose outline is outline. It answers st as it is to run,
// or why the replay hands over here. On exactly the recorded page that is
// st itself and no reason: what an exact replay does. On a page that
// differs, a step that may run there comes back as the step recorded on
// this page (its outline's SHA-256 is this page's), so the replay's own
// check passes; one that may not comes back with the reason.
func (t *tolerance) step(ctx context.Context, cs *mcp.ClientSession, i int, st ScriptStep, snap, outline string) (ScriptStep, string) {
	t.pending = false
	if !t.on {
		return st, ""
	}
	if st.Tool == ConfirmTool && t.let > 0 {
		return st, fmt.Sprintf("the page changed since the recorded run (%s on a page that differed), and a replay never sends over a change: read the page and tell the person afresh what will be sent", plural(t.let, "action"))
	}
	if sha(outline) == st.OutlineSHA {
		return st, ""
	}
	// What an exact replay says, then why this one didn't carry on.
	differs, tooBig := edits(st.Outline, outline)
	if tooBig != nil {
		differs = firstDifference(st.Outline, outline)
	}
	if _, err := st.block(snap, i, t.red); err != nil {
		differs = err.Error() + " (" + differs + ")"
	}
	no := func(because string) (ScriptStep, string) {
		because = strings.TrimSuffix(because, ": "+differs) // the lines just named
		return st, "the page differs from the one recorded: " + differs + "; the replay didn't carry on, because " + because
	}
	switch {
	case st.Tool == ConfirmTool || i > 0 && t.script[i-1].Tool == ConfirmTool:
		return no("a send is only replayed on exactly the recorded page")
	case len(st.Targets) == 0:
		return no("the action is on the page as a whole, not on an element with a form of its own")
	case len(st.Places) != len(st.Targets) || !validNear(st):
		return no("the script didn't keep the form its element sat in")
	}
	if errors.Is(tooBig, sley.ErrTooBig) {
		return no("the page is too big to compare with the recorded one")
	}
	if why := t.fit(st, snap); why != "" {
		return no(why)
	}
	if secretive(ctx, cs, snap) {
		return no("the page has, or may have, a field for a password, a code or a card, and nothing is taken on trust beside one")
	}
	st.OutlineSHA, t.pending = sha(outline), true
	return st, ""
}

// ran notes that the step the last call of step answered did run.
func (t *tolerance) ran() {
	if t.pending {
		t.let, t.pending = t.let+1, false
	}
}

// fit says why st's elements aren't where they were recorded on the page
// snap shows, or "": each is found by role and name, on the same line of
// a form or region that is, line for line, the one recorded.
func (t *tolerance) fit(st ScriptStep, snap string) string {
	lines := strings.Split(snap, "\n")
	for k, l := range st.Targets {
		p := st.Places[k]
		want := st.Regions[p.Region]
		ref, ok := refOf(snap, l, t.red)
		if !ok {
			return "the element it acts on isn't on the page any more"
		}
		at, ok := lineOfRef(lines, ref)
		if !ok {
			return fmt.Sprintf("%s can't be placed on the page", l)
		}
		s, e, ok := regionOf(lines, at)
		if !ok {
			return fmt.Sprintf("%s is no longer in a form of its own", l)
		}
		text, ok := regionText(lines[s:e], t.red)
		switch {
		case !ok:
			return fmt.Sprintf("the form around %s can't be compared", l)
		case sha(text) != want.SHA && want.Text == "":
			return fmt.Sprintf("the form around %s isn't the one recorded", l)
		case sha(text) != want.SHA:
			return fmt.Sprintf("the form around %s changed: %s", l, difference(want.Text, text))
		case at-s != p.Line:
			return fmt.Sprintf("%s isn't where it was in its form", l)
		}
	}
	return ""
}

// plural is n things, in words: "1 action", "2 actions".
func plural(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return fmt.Sprintf("%d %ss", n, thing)
}
