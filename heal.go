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
	"strconv"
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
	// RefindEdits is how far a renamed element's name may be from the
	// recorded one to be the same element: one edit (a character added,
	// dropped or changed, or two neighbours swapped: sley.Distance),
	// ignoring case and spacing. One edit is a typo mended, a colon, a
	// hyphen, an asterisk or a plural. Two already reach names that mean
	// the opposite: "Subscribe" and "Unsubscribe", "Include" and
	// "Exclude", "Sign in" and "Sign up" are two apart.
	RefindEdits = 1
	// RefindShare: and that one edit must be at most a quarter of the
	// longer name, so a name under four characters is found again only if
	// it differs in case or spacing alone: "Mr" and "Mrs", "On" and "No"
	// are one edit apart.
	RefindShare = 4
	// RefindMargin is how much further from the recorded name every other
	// element of that role on the page must be than the one taken: two
	// edits, one more than RefindEdits. Distance is a metric, so an
	// element within one edit of the one taken is within RefindEdits+1 of
	// the recorded name: the margin leaves no other element that could
	// itself pass for the one taken ("Address line 1" beside "Address
	// line 2").
	RefindMargin = 2
	// MaxRefindName bounds, in characters, a name an element is looked
	// for by, and MaxRefindRole the elements of one role on a page among
	// which one is: past either the replay hands over rather than compare
	// on.
	MaxRefindName = 128
	MaxRefindRole = 512
	// MaxChanged bounds what the record keeps of where a page differed for
	// one action a tolerant replay did on it.
	MaxChanged = 1 << 10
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
		// order), read as line for line where as many came as went.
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
		if len(gone) != len(came) {
			// Not line for line: what went, then what came.
			for _, g := range gone {
				say("it no longer has " + show(g))
			}
			gone = nil
		}
		for k, c := range came {
			switch {
			case k < len(gone) && strings.TrimSpace(gone[k]) == strings.TrimSpace(c):
				say(show(c) + " is nested differently")
			case k < len(gone):
				say(show(gone[k]) + " is now " + show(c))
			default:
				say("it now has " + show(c))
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
// outermost block around it, below the page's own, that holds both a
// field and a button: never a smaller one inside it, since a field with a
// button of its own (a date and its calendar) is still in its form
// (review of roadmap 12, finding 2). Where only the page's own block
// holds both, that is its region. ok is false when there is neither: the
// element's region is then the whole page, and it can only be replayed on
// exactly the recorded one.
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
	own := -1
	var ownEnd int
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
		if (own < 0 || n > 0) && fields > 0 && buttons > 0 {
			own, ownEnd = s, e // the outermost below the page's own block (n is 0)
		}
	}
	if own < 0 {
		return 0, 0, false
	}
	return own, ownEnd, true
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
		if !ok || !alone(snapshot, st.Targets[len(places)], red) { // or one of several that read alike (doubt.go)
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
var secretField = regexp.MustCompile(`(?im)^\s*- '?(?:textbox|searchbox|spinbutton|combobox)\b[^\n]*"[^"\n]*(` + secretWords + `)[^"\n]*"`)

// secretWords are what such a field is named for.
const secretWords = `pass ?word|passcode|passphrase|\bpin\b|security (?:code|answer)|one[- ]time|verification code|\botp\b|card ?number|\bcvc\b|\bcvv\b`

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
// for line, the one recorded; or one element of a form, gone by its name,
// is found again under a new one (refind). It never lets a send through:
// a confirmation, and the action after one, run only on exactly the
// recorded page, and once anything was let through, the next
// confirmation is handed to Claude, who reads the page and tells the
// person afresh what will be sent.
type tolerance struct {
	on      bool
	script  []ScriptStep
	rp      *ActReplay // its Tolerated is the record of what ran on a page that differed
	red     redactor
	pending *Tolerated // the action about to run, if it is one of them
	said    bool       // the reason it handed over already says what it tolerated
}

func newTolerance(q ActQuestion, script []ScriptStep, rp *ActReplay, red redactor) *tolerance {
	return &tolerance{on: tolerant(q), script: script, rp: rp, red: red}
}

// Tolerated is one action a tolerant replay did although the page
// differed from the recorded one: which action (from 1), where the page
// differed (the first lines of the edit script, at most MaxChanged; never
// in the action's own form, which was the one recorded but for a name
// found again), and each element it found again under a new name.
type Tolerated struct {
	At      int       `json:"at"`
	Changed string    `json:"changed"`
	Refound []Refound `json:"refound,omitempty"`
}

// step is what a replay does with step i of its script, st, on the page
// snap shows, whose outline is outline. It answers st as it is to run,
// or why the replay hands over here. On exactly the recorded page that is
// st itself and no reason: what an exact replay does. On a page that
// differs, a step that may run there comes back as the step recorded on
// this page (its outline's SHA-256 is this page's), so the replay's own
// check passes; one that may not comes back with the reason.
func (t *tolerance) step(ctx context.Context, cs *mcp.ClientSession, i int, st ScriptStep, snap, outline string) (ScriptStep, string) {
	t.pending = nil
	if !t.on {
		return st, ""
	}
	if st.Tool == ConfirmTool && len(t.rp.Tolerated) > 0 {
		t.said = true
		return st, "the page changed since the recorded run, and a replay never sends over a change: read the page and tell the person afresh what will be sent (" + t.summary() + ")"
	}
	if sha(outline) == st.OutlineSHA {
		return st, ""
	}
	// What an exact replay says, then why this one didn't carry on.
	differs, tooBig := edits(st.Outline, outline)
	if tooBig != nil {
		differs = firstDifference(st.Outline, outline)
	}
	changed := differs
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
	targets, found, why := t.fit(st, snap)
	if why != "" {
		return no(why)
	}
	if secretive(ctx, cs, snap) {
		return no("the page has, or may have, a field for a password, a code or a card, and nothing is taken on trust beside one")
	}
	st.Targets, st.OutlineSHA = targets, sha(outline)
	t.pending = &Tolerated{At: i + 1, Changed: clip(changed, MaxChanged), Refound: found}
	return st, ""
}

// ran notes that the step the last call of step answered did run: if the
// page differed, the record says so.
func (t *tolerance) ran() {
	if t.pending != nil {
		t.rp.Tolerated, t.pending = append(t.rp.Tolerated, *t.pending), nil
	}
}

// summary is what the replay did on pages that differed, in a line: each
// action, where the page differed, and each element found again, from,
// to and how close.
func (t *tolerance) summary() string {
	var said []string
	for _, tol := range t.rp.Tolerated {
		s := fmt.Sprintf("action %d ran although %s", tol.At, tol.Changed)
		for _, f := range tol.Refound {
			s += fmt.Sprintf(", on %s for %s, %s apart", f.To, f.From, plural(f.Edits, "edit"))
		}
		said = append(said, s)
	}
	return strings.Join(said, "; ")
}

// note is what Claude is told, when the replay hands over, of the actions
// already done on a page that differed: it didn't choose them, and an
// element found again by its name is worth a look.
func (t *tolerance) note() string {
	if !t.on || t.said || len(t.rp.Tolerated) == 0 {
		return ""
	}
	return "Some of that was done on a page that differed from the recorded one (each action's own form was the one recorded, but for a name found again): " + clip(t.summary(), 2*MaxChanged) + ".\n"
}

// told is what a replay that did the whole script says of the pages that
// differed, for the step's answer: the run page shows it.
func (t *tolerance) told() string {
	if !t.on || len(t.rp.Tolerated) == 0 {
		return ""
	}
	return " Since that run the page had changed: " + clip(t.summary(), 2*MaxChanged) + "."
}

// validTolerated says whether what a replay's record says it tolerated is
// something a tolerant replay can have done: actions of its script, in
// order, no more than it replayed, each saying where the page differed
// within MaxChanged; at most one element found again in an action, which
// keeps its role, its names at most RefindEdits apart.
func validTolerated(r *ActReplay) bool {
	if r == nil {
		return true
	}
	last := 0
	for _, tol := range r.Tolerated {
		if tol.At <= last || tol.At > r.Steps || tol.Changed == "" || len(tol.Changed) > MaxChanged {
			return false
		}
		last = tol.At
		if len(tol.Refound) > 1 {
			return false
		}
		for _, f := range tol.Refound {
			if f.From.Role == "" || f.From.Role != f.To.Role || f.From.Nth < 0 || f.To.Nth < 0 || f.Edits < 0 || f.Edits > RefindEdits {
				return false
			}
		}
	}
	return len(r.Tolerated) <= r.Replayed
}

// Refound is an element a tolerant replay found again under a new name:
// the locator recorded, the one taken for it, and how many edits apart
// their names are.
type Refound struct {
	From  Locator `json:"from"`
	To    Locator `json:"to"`
	Edits int     `json:"edits"`
}

// fit says where st's elements are on the page snap shows: its targets as
// they are found there, those found again under a new name, or why the
// step doesn't fit the page. A step fits when every element is found by
// role and name, on the same line of a form or region that is, line for
// line, the one recorded; or when one of its elements, no more, is gone
// and exactly one element can be taken for it (refind), its form
// otherwise the one recorded.
func (t *tolerance) fit(st ScriptStep, snap string) (targets []Locator, found []Refound, why string) {
	lines := strings.Split(snap, "\n")
	targets = append([]Locator(nil), st.Targets...)
	// Where each region is now, by a target found in it; the targets gone.
	type block struct {
		start, end int
		by         Locator
		moved      bool // a target isn't on its line of it
	}
	now := make([]*block, len(st.Regions))
	gone := make([][]int, len(st.Regions))
	taken := map[string]bool{}
	for k, l := range st.Targets {
		p := st.Places[k]
		if why := t.alike(st, l, snap); why != "" { // doubt.go
			return nil, nil, why
		}
		ref, ok := refOf(snap, l, t.red)
		if !ok {
			gone[p.Region] = append(gone[p.Region], k)
			continue
		}
		at, ok := lineOfRef(lines, ref)
		if !ok {
			return nil, nil, fmt.Sprintf("%s can't be placed on the page", l)
		}
		s, e, ok := regionOf(lines, at)
		if !ok {
			return nil, nil, fmt.Sprintf("%s is no longer in a form of its own", l)
		}
		b := &block{start: s, end: e, by: l, moved: at-s != p.Line}
		if was := now[p.Region]; was != nil && (was.moved || was.start != s) {
			b = was
			b.moved = true
		}
		now[p.Region], taken[ref] = b, true
	}
	missing := 0
	for _, g := range gone {
		missing += len(g)
	}
	for r, want := range st.Regions {
		switch b := now[r]; {
		case missing > 1 && len(gone[r]) > 0:
			// One action finds at most one element again: two renamed at
			// once is more than a name changing.
			return nil, nil, fmt.Sprintf("%d of its elements are gone, %s among them", missing, st.Targets[gone[r][0]])
		case b != nil && b.moved && len(gone[r]) == 1:
			return nil, nil, fmt.Sprintf("%s isn't where it was in its form", b.by)
		case len(gone[r]) == 1:
			k, start := gone[r][0], -1
			if b != nil {
				start = b.start
			}
			if want.Text == "" {
				return nil, nil, fmt.Sprintf("%s is gone, and its form was too big to keep, so it can't be looked for", st.Targets[k])
			}
			to, d, why := t.refind(lines, snap, st.Targets[k], strings.Split(want.Text, "\n"), st.Places[k].Line, start, taken)
			if why != "" {
				return nil, nil, why
			}
			targets[k], found = to, append(found, Refound{From: st.Targets[k], To: to, Edits: d})
		case b != nil:
			text, ok := regionText(lines[b.start:b.end], t.red)
			switch {
			case !ok:
				return nil, nil, fmt.Sprintf("the form around %s can't be compared", b.by)
			case sha(text) != want.SHA && want.Text == "":
				return nil, nil, fmt.Sprintf("the form around %s isn't the one recorded", b.by)
			case sha(text) != want.SHA:
				return nil, nil, fmt.Sprintf("the form around %s changed: %s", b.by, difference(want.Text, text))
			case b.moved:
				return nil, nil, fmt.Sprintf("%s isn't where it was in its form", b.by)
			}
		}
	}
	return targets, found, ""
}

// node is a line of an outline, read: how far it is indented, its role
// and name, what follows them in its key (" [checked]"), and its text.
type node struct {
	indent     int
	key        string // role, name and the rest, out of YAML's quotes
	role, name string
	rest       string
	value      string
}

var nodeKey = regexp.MustCompile(`^([a-z]+)(?: "((?:[^"\\]|\\.)*)")?`)

// nodeOf reads a line of an outline; ok is false for one that names no
// element or text (a property, the fence around a snapshot).
func nodeOf(line string) (n node, ok bool) {
	if n.indent, ok = indentOf(line); !ok {
		return n, false
	}
	s, after := line[n.indent+2:], ""
	switch i := strings.Index(s, ": "); {
	case strings.HasPrefix(s, "'"):
		// A key in YAML's single quotes, a quote in it doubled.
		end := 1
		for ; end < len(s); end++ {
			if s[end] == '\'' {
				if end+1 < len(s) && s[end+1] == '\'' {
					end++
					continue
				}
				break
			}
		}
		if end >= len(s) {
			return n, false
		}
		n.key, after = strings.ReplaceAll(s[1:end], "''", "'"), s[end+1:]
	case i >= 0:
		n.key, after = s[:i], s[i:]
	default:
		n.key = strings.TrimSuffix(s, ":")
	}
	if v, has := strings.CutPrefix(after, ": "); has {
		n.value = v
		if u, err := strconv.Unquote(v); err == nil && strings.HasPrefix(v, `"`) {
			n.value = u
		} else if len(v) >= 2 && strings.HasPrefix(v, "'") && strings.HasSuffix(v, "'") {
			n.value = strings.ReplaceAll(v[1:len(v)-1], "''", "'")
		}
	}
	m := nodeKey.FindStringSubmatch(n.key)
	if m == nil {
		return n, false
	}
	n.role, n.name, n.rest = m[1], m[2], n.key[len(m[0]):]
	if u, err := strconv.Unquote(`"` + m[2] + `"`); err == nil {
		n.name = u
	}
	return n, true
}

// fold is a name as names are compared: lower case, runs of space as one.
func fold(name string) string { return strings.Join(strings.Fields(strings.ToLower(name)), " ") }

// closeEnough says whether a name d edits from another may be the same
// element's: no edits at all, or at most RefindEdits, each at most one
// RefindShare-th of the longer name.
func closeEnough(a, b string, d int) bool {
	return d == 0 || d <= RefindEdits && d*RefindShare <= max(len([]rune(a)), len([]rune(b)))
}

// secretName is a name for a password, a passcode, a PIN, a one-time or
// security code, or a card: no element is found again from or to one.
var secretName = regexp.MustCompile(`(?i)` + secretWords)

var refMark = regexp.MustCompile(`\[ref=([a-z0-9]+)\]`)

// refind looks for old, an element of a script step that the page (lines,
// of snap) no longer has by its role and name, under a new name. It takes
// the one element of the same role whose name is close enough to the
// recorded one (closeEnough, by sley.Distance, the person's details as
// placeholders) and clearly closer than any other element of that role on
// the page (RefindMargin), if it sits in the same place of the same form:
// rec is the form as recorded, line the element's line in it, and start,
// if not negative, the line the form must begin on now. taken are refs
// the step's other targets have. It answers the element's locator and how
// many edits apart the names are, or why none is taken: when in doubt it
// takes none, since a wrong element is far worse than a hand-over.
func (t *tolerance) refind(lines []string, snap string, old Locator, rec []string, line, start int, taken map[string]bool) (to Locator, edits int, why string) {
	no := func(format string, args ...any) (Locator, int, string) {
		return Locator{}, 0, fmt.Sprintf("%s is gone, and ", old) + fmt.Sprintf(format, args...)
	}
	a := fold(old.Name)
	switch {
	case a == "":
		return no("an element without a name is never looked for")
	case len([]rune(a)) > MaxRefindName:
		return no("its name is too long to look for another like it")
	case secretName.MatchString(old.Name):
		return no("an element named for a password, a code or a card is never looked for")
	}
	// Every element of its role on the page, never of another, by how far
	// its name is from the recorded one: the nearest, and the next.
	type near struct {
		at   int
		name string
		d    int
	}
	var best, next *near
	same := 0
	for i, l := range lines {
		n, ok := nodeOf(l)
		if !ok || n.role != old.Role {
			continue
		}
		if same++; same > MaxRefindRole {
			return no("the page has too many elements of its role to tell apart")
		}
		name := t.red.text(n.name)
		d, within := sley.Distance(a, fold(name), RefindEdits+RefindMargin-1)
		if !within {
			continue
		}
		switch c := (&near{i, name, d}); {
		case best == nil || d < best.d:
			best, next = c, best
		case next == nil || d < next.d:
			next = c
		}
	}
	switch {
	case best == nil || !closeEnough(a, fold(best.name), best.d):
		return no("no %s on the page has a name within %s of it", old.Role, plural(RefindEdits, "edit"))
	case next != nil && next.d < best.d+RefindMargin:
		return no("%q and %q are both too close to its name to tell apart", best.name, next.name)
	case secretName.MatchString(best.name):
		return no("%q is named for a password, a code or a card", best.name)
	case best.d > 0 && unsure(a, fold(best.name)) != "": // doubt.go
		return no("%q %s", best.name, unsure(a, fold(best.name)))
	}
	m := refMark.FindStringSubmatch(lines[best.at])
	if m == nil || taken[m[1]] {
		return no("%q can't be acted on, or the step already acts on it", best.name)
	}
	s, e, ok := regionOf(lines, best.at)
	if !ok || start >= 0 && s != start {
		return no("%q isn't in the form it was in", best.name)
	}
	text, ok := regionText(lines[s:e], t.red)
	if !ok {
		return no("the form around %q can't be compared", best.name)
	}
	if why := samePlace(rec, strings.Split(text, "\n"), line, best.at-s, old.Name, best.name); why != "" {
		return no("%q %s", best.name, why)
	}
	to, ok = locatorOf(snap, m[1], t.red)
	if !ok || to.Role != old.Role {
		return no("%q can't be named by role and name", best.name)
	}
	return to, best.d, ""
}

// samePlace says why the element on line u of cur, a form as the page
// shows it now, isn't in the place the element on line t of rec, that
// form as recorded, was; or "". The two are aligned line by line
// (sley.Align: lines that are the same in both, in order), and the place
// of a line that changed is between the same unchanged neighbours. The
// element is in the same place when its line is the recorded element's
// line renamed, and every other line that changed is one that carries the
// name (its label's text) with the new name in the old one's place: the
// form is the one recorded but for the name. A line added or gone, or
// changed in any other way, and it isn't.
func samePlace(rec, cur []string, t, u int, oldName, newName string) string {
	pairs, err := sley.Align(len(rec), len(cur), func(i, j int) int {
		if rec[i] == cur[j] {
			return 1
		}
		return 0
	})
	if err != nil {
		return "is in a form too big to compare with the recorded one"
	}
	renamed := func(s string) string { return strings.ReplaceAll(s, oldName, newName) }
	changed := func() string {
		return "is in a form that changed in more than that name: " + difference(strings.Join(rec, "\n"), strings.Join(cur, "\n"))
	}
	seen := false
	i, j := 0, 0
	for _, p := range append(pairs, sley.Pair{A: len(rec), B: len(cur)}) {
		// The lines that changed between two that didn't.
		if p.A-i != p.B-j {
			return changed()
		}
		for ; i < p.A; i, j = i+1, j+1 {
			r, okR := nodeOf(rec[i])
			c, okC := nodeOf(cur[j])
			same := okR && okC && r.indent == c.indent && r.role == c.role
			switch {
			case i == t && j == u:
				// The element itself: its line, but for the name.
				if !same || r.name != oldName || c.name != newName || r.rest != c.rest || renamed(r.value) != c.value {
					return "isn't the recorded element under a new name"
				}
				seen = true
			case i == t || j == u:
				return "isn't in the same place in its form"
			case !same || renamed(r.key) != c.key || renamed(r.value) != c.value:
				return changed()
			}
		}
		i, j = p.A+1, p.B+1
	}
	if !seen {
		return "isn't in the same place in its form"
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
