package pirn

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// The rules of heal.go, on outlines written here (roadmap 12.2). What an
// act step does with them is in heal_test.go.

// TestInv_ReplaySaysWhereThePageReallyDiffers: where a page differs from
// the recorded one is read from the shortest edit script between the two
// outlines (sley.Diff): one line added, gone or changed is named as that
// line, and no line after it; at most MaxDiffLines lines, each cut, with
// a count of the rest; only the part of the page the step kept is
// compared, and a change that reaches the cut isn't named; when the two
// are too big for an edit script it says the first line that isn't the
// same, as before. (Roadmap 12.2: comparing line 1 with line 1, one
// inserted line made every later line "differ".)
func TestInv_ReplaySaysWhereThePageReallyDiffers(t *testing.T) {
	page := "- heading \"Contact us\"\n- textbox \"Name\"\n- textbox \"Email\"\n- button \"Send\""
	for name, c := range map[string]struct{ now, want string }{
		"added":   {strings.Replace(page, "- textbox \"Name\"", "- status: 3 places left\n- textbox \"Name\"", 1), `it now has "- status: 3 places left"`},
		"gone":    {strings.Replace(page, "- textbox \"Email\"\n", "", 1), `it no longer has "- textbox \"Email\""`},
		"changed": {strings.Replace(page, "Contact us", "Contact our team", 1), `"- heading \"Contact us\"" is now "- heading \"Contact our team\""`},
		"two":     {"- banner\n" + strings.Replace(page, "\"Send\"", "\"Send it\"", 1), `it now has "- banner"; "- button \"Send\"" is now "- button \"Send it\""`},
		"indent":  {strings.Replace(page, "- textbox \"Name\"", "  - textbox \"Name\"", 1), `"- textbox \"Name\"" is nested differently`},
	} {
		if got := difference(page, c.now); got != c.want {
			t.Errorf("%s: %s\nwant %s", name, got, c.want)
		}
	}
	// Bounded: the first MaxDiffLines lines, each cut, and how many more.
	var now []string
	for i := 0; i < 20; i++ {
		now = append(now, fmt.Sprintf("- text: %d %s", i, strings.Repeat("x", 500)))
	}
	got := difference(page, strings.Join(now, "\n")+"\n"+page)
	if strings.Count(got, "it now has") != MaxDiffLines || !strings.HasSuffix(got, "(and 14 more lines differ)") || len(got) > MaxDiffLines*(MaxDiffLine+40) {
		t.Errorf("not bounded (%d bytes): %s", len(got), got)
	}
	// A step keeps MaxOutline of its outline: a change inside the kept part
	// is named, one past it can't be, and what the cut itself makes differ
	// isn't named either.
	var long []string
	for i := 0; len(strings.Join(long, "\n")) < 2*MaxOutline; i++ {
		long = append(long, fmt.Sprintf("- text: line %d", i))
	}
	whole := strings.Join(long, "\n")
	kept := clip(whole, MaxOutline)
	early := strings.Replace(whole, "- text: line 3\n", "- text: line three\n", 1)
	late := strings.Replace(whole, long[len(long)-2], "- text: the last but one", 1)
	grown := "- banner\n" + whole
	for name, c := range map[string]struct{ now, want string }{
		"early": {early, `"- text: line 3" is now "- text: line three"`},
		"late":  {late, "it differs past the part of the page the script kept"},
		"grown": {grown, `it now has "- banner"`},
	} {
		if got := difference(kept, c.now); got != c.want {
			t.Errorf("cut, %s: %s\nwant %s", name, got, c.want)
		}
	}
	// Too big for an edit script: the first line that differs, as before.
	a, b := strings.Repeat("a\n", 4000), strings.Repeat("b\n", 2000)
	if got := difference(a, b); got != firstDifference(a, b) || got != `"a" is now "b"` {
		t.Errorf("too big: %s", got)
	}
	// A step whose outline's text went to keep the record small.
	if got := difference("", page); !strings.Contains(got, "SHA-256") {
		t.Errorf("no text kept: %s", got)
	}
}

// Snapshots as Playwright MCP gives them for reed's practice forms, fence
// and all (taken from the forms' own pages).
const (
	contactSnap = "```yaml\n" + `- generic [active] [ref=e1]:
  - heading "Contact us" [level=1] [ref=e2]
  - generic [ref=e3]:
    - generic [ref=e4]:
      - text: Full name
      - textbox "Full name" [ref=e5]
    - generic [ref=e6]:
      - text: Email
      - textbox "Email" [ref=e7]
    - generic [ref=e8]:
      - text: Phone
      - textbox "Phone" [ref=e9]
    - generic [ref=e10]:
      - text: Message
      - textbox "Message" [ref=e11]
    - button "Send" [ref=e12]` + "\n```"
	conditionalSnap = `- generic [active] [ref=e1]:
  - region "Cookies" [ref=e2]:
    - paragraph [ref=e3]: We use cookies to remember your visit.
    - button "Accept" [ref=e4]
  - heading "Book a visit" [level=1] [ref=e5]
  - generic [ref=e6]:
    - generic [ref=e7]:
      - text: Your name
      - textbox "Your name" [ref=e8]
    - group "Do you need parking?" [ref=e9]:
      - generic [ref=e10]: Do you need parking?
      - generic [ref=e11]:
        - radio "Yes" [ref=e12]
        - text: "Yes"
      - generic [ref=e13]:
        - radio "No" [ref=e14]
        - text: "No"
    - button "Book" [ref=e15]`
	iframeSnap = `- generic [active] [ref=e1]:
  - heading "The weekly digest" [level=1] [ref=e2]
  - paragraph [ref=e3]: Sign up below.
  - iframe [ref=e4]:
    - generic [ref=f1e2]:
      - generic [ref=f1e3]:
        - text: Email
        - textbox "Email" [ref=f1e4]
      - generic [ref=f1e5]:
        - text: How often
        - combobox "How often" [ref=f1e6]:
          - option "Daily" [selected]
          - option "Weekly"
      - button "Subscribe" [ref=f1e7]`
	wizardSnap = `- generic [active] [ref=e1]:
  - heading "Workshop registration" [level=1] [ref=e2]
  - generic [ref=e4]:
    - 'heading "Step 1 of 3: you" [level=2] [ref=e5]'
    - generic [ref=e6]:
      - text: Name
      - textbox "Name" [ref=e7]
    - generic [ref=e8]:
      - text: Email
      - textbox "Email" [ref=e9]
    - button "Next" [ref=e10]`
	tricksSnap = `- generic [active] [ref=e1]:
  - heading "Unlock your account" [level=1] [ref=e2]
  - generic [ref=e4]:
    - text: Passcode
    - note [ref=e5]: six characters
    - textbox "Passcode six characters" [ref=e6]
  - generic [ref=e8]:
    - text: PIN
    - textbox "PIN" [ref=e9]`
	namedSnap = `- generic [ref=e1]:
  - form "Newsletter" [ref=e2]:
    - generic [ref=e3]:
      - textbox "Postcode" [ref=e4]
      - button "Find address" [ref=e5]
    - textbox "Email" [ref=e6]
    - button "Subscribe" [ref=e7]
  - dialog "Cookies" [ref=e8]:
    - button "Accept" [ref=e9]`
)

// TestInv_AnElementsOwnForm: the form or region a tolerant replay compares
// is, for every field and button of reed's practice forms as Playwright
// shows them, the form's own block: the smallest block around the element
// holding both a field and a button, since a <form> without a name is a
// plain group in the outline (a radio's is its form, not its fieldset; a
// field's inside a frame is the form inside the frame; a wizard's is the
// step shown). A block the outline names a form, a search or a dialog
// wins over a smaller one inside it. An element with neither around it (a
// banner's button, a page with no button at all) has the whole page for
// its region: it keeps no form, and replays only exactly. (Roadmap 12.2.)
func TestInv_AnElementsOwnForm(t *testing.T) {
	for name, c := range map[string]struct {
		snap, ref, first, last string // the region's first and last lines, "" for none
	}{
		"a field":            {contactSnap, "e7", "- generic [ref=e3]:", `- button "Send" [ref=e12]`},
		"the button":         {contactSnap, "e12", "- generic [ref=e3]:", `- button "Send" [ref=e12]`},
		"a radio":            {conditionalSnap, "e12", "- generic [ref=e6]:", `- button "Book" [ref=e15]`},
		"a banner's button":  {conditionalSnap, "e4", "- generic [active] [ref=e1]:", `- button "Book" [ref=e15]`},
		"in a frame":         {iframeSnap, "f1e4", "- generic [ref=f1e2]:", `- button "Subscribe" [ref=f1e7]`},
		"a dropdown":         {iframeSnap, "f1e6", "- generic [ref=f1e2]:", `- button "Subscribe" [ref=f1e7]`},
		"a wizard's step":    {wizardSnap, "e7", "- generic [ref=e4]:", `- button "Next" [ref=e10]`},
		"no button":          {tricksSnap, "e9", "", ""},
		"the page's body":    {contactSnap, "e1", "", ""},
		"a headline":         {contactSnap, "e2", "- generic [active] [ref=e1]:", `- button "Send" [ref=e12]`},
		"a named form":       {namedSnap, "e4", `- form "Newsletter" [ref=e2]:`, `- button "Subscribe" [ref=e7]`},
		"a dialog":           {namedSnap, "e9", `- dialog "Cookies" [ref=e8]:`, `- button "Accept" [ref=e9]`},
		"a named form's own": {namedSnap, "e6", `- form "Newsletter" [ref=e2]:`, `- button "Subscribe" [ref=e7]`},
	} {
		lines := strings.Split(c.snap, "\n")
		at, ok := lineOfRef(lines, c.ref)
		if !ok {
			t.Fatalf("%s: no %s", name, c.ref)
		}
		s, e, ok := regionOf(lines, at)
		if !ok {
			if c.first != "" {
				t.Errorf("%s: no region", name)
			}
			continue
		}
		if c.first == "" || strings.TrimSpace(lines[s]) != c.first || strings.TrimSpace(lines[e-1]) != c.last {
			t.Errorf("%s: its region is\n%s", name, strings.Join(lines[s:e], "\n"))
		}
	}
	// As a step keeps it: indented from the block's own line, no refs, the
	// person's details as placeholders; the element's line counted from 0.
	lines := strings.Split(wizardSnap, "\n")
	text, ok := regionText(lines[2:], newRedactor(map[string]string{"⟨email⟩": "Email"}))
	if want := "- generic:\n  - 'heading \"Step 1 of 3: you\" [level=2]'\n  - generic:\n    - text: Name\n    - textbox \"Name\"\n  - generic:\n    - text: ⟨email⟩\n    - textbox \"⟨email⟩\"\n  - button \"Next\""; !ok || text != want {
		t.Errorf("kept as:\n%s", text)
	}
	// Roles are read from a key in YAML's quotes too; a property is no role.
	for line, want := range map[string]string{`    - 'heading "Step 1 of 3: you" [level=2] [ref=e5]'`: "heading", "  - /url: https://example.org": "", "- text: Email": "text", "- generic:": "generic", "```yaml": "", `- button "Send"`: "button"} {
		if got := roleOf(line); got != want {
			t.Errorf("roleOf(%q) = %q", line, got)
		}
	}
}

// TestInv_AStepKeepsWhereItsElementsSat: a step on several elements of
// one form keeps the form once and a place for each; elements of two
// forms keep both; a step with an element that has no form of its own
// keeps none at all, so it replays only exactly; a form too big to keep
// as text (MaxRegion), or past what a step keeps together (MaxOutline),
// is kept by its SHA-256 alone; and a result over MaxResult drops the
// forms' text before anything else. (Roadmap 12.2: inside MaxResult.)
func TestInv_AStepKeepsWhereItsElementsSat(t *testing.T) {
	red := newRedactor(nil)
	step := func(snap string, refs ...string) ScriptStep {
		st := ScriptStep{Tool: "browser_fill_form"}
		var fields []map[string]string
		for range refs {
			st.Targets = append(st.Targets, Locator{Role: "textbox"})
		}
		for _, r := range refs {
			fields = append(fields, map[string]string{"target": r})
		}
		in, _ := json.Marshal(map[string]any{"fields": fields})
		return near(st, in, snap, red)
	}
	one := step(contactSnap, "e5", "e7", "e11")
	if len(one.Regions) != 1 || !reflect.DeepEqual(one.Places, []Place{{0, 3}, {0, 6}, {0, 12}}) || !strings.HasPrefix(one.Regions[0].Text, "- generic:\n  - generic:\n    - text: Full name") || one.Regions[0].SHA != sha(one.Regions[0].Text) || !validNear(one) {
		t.Errorf("one form: %+v %+v", one.Regions, one.Places)
	}
	two := step(namedSnap, "e6", "e9", "e4")
	if len(two.Regions) != 2 || !reflect.DeepEqual(two.Places, []Place{{0, 4}, {1, 1}, {0, 2}}) || !validNear(two) {
		t.Errorf("two forms: %+v %+v", two.Regions, two.Places)
	}
	for name, st := range map[string]ScriptStep{"no form": step(tricksSnap, "e9"), "one without": step(conditionalSnap, "e8", "e1"), "no such ref": step(contactSnap, "e5", "e99"), "no element": step(contactSnap)} {
		if len(st.Regions)+len(st.Places) != 0 {
			t.Errorf("%s: kept %+v %+v", name, st.Regions, st.Places)
		}
	}
	// Too big to keep as text.
	big := func(lines int) string {
		var b strings.Builder
		b.WriteString("- generic [ref=e1]:\n  - generic [ref=e2]:\n    - textbox \"Email\" [ref=e3]\n    - button \"Send\" [ref=e4]\n")
		for i := 0; i < lines; i++ {
			fmt.Fprintf(&b, "    - paragraph: line %d of the small print\n", i)
		}
		return strings.TrimRight(b.String(), "\n")
	}
	if st := step(big(200), "e3"); len(st.Regions) != 1 || st.Regions[0].Text != "" || len(st.Regions[0].SHA) != 64 || !validNear(st) {
		t.Errorf("a big form: %d bytes of text kept", len(st.Regions[0].Text))
	}
	small := step(big(60), "e3")
	if n := len(small.Regions[0].Text); n == 0 || n > MaxRegion {
		t.Errorf("a small form: %d bytes kept", n)
	}
	// Over MaxResult, the forms' text goes first: every action and
	// screenshot stays, and the forms are still matched by their SHA-256.
	res := ActResult{Calls: []ActCall{{Tool: "browser_click", Shot: "data:image/jpeg;base64," + strings.Repeat("A", MaxResult-2000)}}, Script: []ScriptStep{small, small}}
	fitAct(&res)
	if b, _ := json.Marshal(res); len(b) > MaxResult || res.Calls[0].Shot == "" || res.Script[0].Regions[0].Text != "" || res.Script[0].Regions[0].SHA != small.Regions[0].SHA || len(res.Script) != 2 {
		t.Errorf("over MaxResult: %d bytes, screenshot kept %v, script %+v", len(b), res.Calls[0].Shot != "", res.Script)
	}
}

// TestInv_FieldsATolerantReplayTrustsNothingBeside: the outline's lines
// that name a field for a password, a passcode, a PIN, a one-time or
// security code, or a card, in a key YAML quotes too; and not a field
// that only sounds like one, or a button about a password.
func TestInv_FieldsATolerantReplayTrustsNothingBeside(t *testing.T) {
	for line, want := range map[string]bool{
		`- textbox "Password" [ref=e8]`:                           true,
		`  - textbox "Confirm pass word"`:                         true,
		`- textbox "PIN"`:                                         true,
		`- textbox "Passcode six characters" [ref=e6]`:            true,
		`- 'textbox "One-time code: 6 digits" [ref=e2]'`:          true,
		`- spinbutton "Security code"`:                            true,
		`- textbox "Card number"`:                                 true,
		`- combobox "CVC"`:                                        true,
		`- textbox "Spinning class"`:                              false,
		`- textbox "Postcode"`:                                    false,
		`- textbox "Member code"`:                                 false, // only the browser can tell
		`- button "Reset password"`:                               false,
		`- link "Forgot your password?"`:                          false,
		`- textbox "Email": my password is hunter2`:               false,
		`- paragraph: Enter the password you were sent "by post"`: false,
	} {
		if got := secretField.MatchString(line); got != want {
			t.Errorf("%s: %v", line, got)
		}
	}
}
