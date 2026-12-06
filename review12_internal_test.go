package pirn

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/heedle-ai/reed"
)

// Guards for the findings of the independent review of roadmap 12.2 and
// 12.3 (rule 8), on outlines written here. Those that need a whole act
// step are in review12_test.go.

// basket is a page of rows that read alike: each a quantity and a button.
const basket = `- generic [ref=e1]:
  - heading "Basket" [level=1] [ref=e2]
  - generic [ref=e3]:
    - text: Tea
  - generic [ref=e4]:
    - spinbutton "Quantity" [ref=e5]
    - button "Update" [ref=e6]
  - generic [ref=e7]:
    - text: Coffee
  - generic [ref=e8]:
    - spinbutton "Quantity" [ref=e9]
    - button "Update" [ref=e10]`

// TestInv_ATolerantReplayNeverChoosesAmongElementsThatReadAlike: an
// element found by role and name is the one recorded only if no other on
// the page reads the same. In a basket of two rows, each a "Quantity" and
// an "Update", a row listed first moves the count onto another row whose
// block is line for line the recorded one; a row gone leaves the other
// row's element alone under the recorded name. So a step on an element
// that isn't the only one of its role and name keeps no form and replays
// only exactly; and a script that kept one all the same (recorded before
// this guard) is handed over: when the locator counts, when the recorded
// page had another, when the page has another now. (Review of roadmap
// 12.2, finding 1.)
func TestInv_ATolerantReplayNeverChoosesAmongElementsThatReadAlike(t *testing.T) {
	red := newRedactor(nil)
	tol := &tolerance{on: true, red: red}
	// As recorded from now on: no form is kept, for either row.
	for _, ref := range []string{"e5", "e9", "e6"} {
		l, _ := locatorOf(basket, ref, red)
		if st := near(ScriptStep{Tool: "browser_type", Targets: []Locator{l}}, []byte(`{"target":"`+ref+`"}`), basket, red); len(st.Places)+len(st.Regions) != 0 {
			t.Errorf("%s, one of two that read alike, kept its form: %+v", ref, st.Places)
		}
	}
	// As a script recorded before this guard kept it.
	kept := func(page, ref string, line int) ScriptStep {
		l, ok := locatorOf(page, ref, red)
		lines := strings.Split(page, "\n")
		at, _ := lineOfRef(lines, ref)
		text, _ := regionText(lines[at-line:at-line+3], red)
		st, _ := scriptStepFor(page, l, red)
		st.Regions, st.Places = []Region{{Text: text, SHA: sha(text)}}, []Place{{Region: 0, Line: line}}
		if !ok || !validNear(st) {
			t.Fatalf("%s: %+v", ref, st)
		}
		return st
	}
	milk := "  - generic [ref=e20]:\n    - text: Milk\n  - generic [ref=e21]:\n    - spinbutton \"Quantity\" [ref=e22]\n    - button \"Update\" [ref=e23]\n  - generic [ref=e3]:"
	teaGone := strings.Replace(basket, "  - generic [ref=e3]:\n    - text: Tea\n  - generic [ref=e4]:\n    - spinbutton \"Quantity\" [ref=e5]\n    - button \"Update\" [ref=e6]\n", "", 1)
	one := strings.Replace(teaGone, "Coffee", "Tea", 1) // a basket of one row
	for name, c := range map[string]struct {
		st       ScriptStep
		now, why string
	}{
		"a row listed first: the count lands on another row":    {kept(basket, "e9", 1), strings.Replace(basket, "  - generic [ref=e3]:", milk, 1), "read like another"},
		"the first row gone: the other is alone under its name": {kept(basket, "e5", 1), teaGone, "read like another"},
		"a second row appears beside the only one":              {kept(one, "e9", 1), strings.Replace(one, "  - generic [ref=e7]:", milk[:strings.LastIndex(milk, "\n")]+"\n  - generic [ref=e7]:", 1), "reads like another"},
		"the second row gone":                                   {kept(basket, "e9", 1), basket[:strings.Index(basket, "\n  - generic [ref=e7]:")], "read like another"},
	} {
		targets, _, why := tol.fit(c.st, c.now)
		if !strings.Contains(why, c.why) {
			ref := ""
			if len(targets) > 0 {
				ref, _ = refOf(c.now, targets[0], red)
			}
			t.Errorf("%s: tolerated, on %s (%q)", name, ref, why)
		}
	}
	// The only one of its role and name, then and now: a change elsewhere
	// is carried on over, as before.
	st := kept(one, "e9", 1)
	if _, _, why := tol.fit(st, strings.Replace(one, `"Basket"`, `"Your basket"`, 1)); why != "" {
		t.Errorf("the only one of its name, the headline reworded: %s", why)
	}
}

// scriptStepFor is a step typing into the element l finds on page, with
// the outline a script keeps.
func scriptStepFor(page string, l Locator, red redactor) (ScriptStep, bool) {
	outline := red.text(outlineOf(page))
	return ScriptStep{Tool: "browser_type", Input: `{"target":"@0"}`, Targets: []Locator{l}, Outline: clip(outline, MaxOutline), OutlineSHA: sha(outline)}, true
}

// transfer is a form whose Date field has a button of its own.
const transfer = `- generic [ref=e1]:
  - heading "Transfer" [level=1] [ref=e2]
  - generic [ref=e3]:
    - generic [ref=e4]:
      - textbox "Date" [ref=e5]
      - button "Open calendar" [ref=e6]
    - generic [ref=e7]:
      - textbox "From account" [ref=e8]
      - textbox "To account" [ref=e9]
    - button "Send" [ref=e10]`

// TestInv_AFieldWithItsOwnButtonIsStillInItsForm: an element's own form
// is the outermost block around it, below the page's own, that holds a
// field and a button, never a smaller one inside it. A Date field with a
// calendar button in a wrapper of their own is in the form the wrapper is
// in: a field added to that form, a box ticked in it, two of its labels
// swapped each hand over, though the wrapper is line for line the one
// recorded; a change outside the form is still carried on over. (Review
// of roadmap 12.2, finding 2: the smallest such block was the wrapper.)
func TestInv_AFieldWithItsOwnButtonIsStillInItsForm(t *testing.T) {
	red := newRedactor(nil)
	date, _ := locatorOf(transfer, "e5", red)
	st := near(ScriptStep{Tool: "browser_type", Targets: []Locator{date}}, []byte(`{"target":"e5"}`), transfer, red)
	if len(st.Regions) != 1 || !strings.HasSuffix(st.Regions[0].Text, `- button "Send"`) || st.Places[0].Line != 2 {
		t.Errorf("the Date field's form is kept as %+v %+v", st.Regions, st.Places)
	}
	tol := &tolerance{on: true, red: red}
	for name, now := range map[string]string{
		"a field added to the form": strings.Replace(transfer, `    - button "Send"`, "    - generic [ref=e20]:\n      - checkbox \"Repeat every month\" [checked] [ref=e21]\n    - button \"Send\"", 1),
		"two labels swapped":        strings.NewReplacer(`"From account"`, `"To account"`, `"To account"`, `"From account"`).Replace(transfer),
		"a field gone from it":      strings.Replace(transfer, "      - textbox \"To account\" [ref=e9]\n", "", 1),
	} {
		if _, _, why := tol.fit(st, now); !strings.Contains(why, "changed") {
			t.Errorf("%s: tolerated (%q)", name, why)
		}
	}
	if _, _, why := tol.fit(st, strings.Replace(transfer, `"Transfer"`, `"Send money"`, 1)); why != "" {
		t.Errorf("the headline reworded: %s", why)
	}
}

// TestInv_OneEditInANumberIsNeverARename: one edit makes a typo mended, a
// colon, a hyphen; in a number it makes another date, size or amount, and
// in a word of a letter or two another row, seat or plan. So an element
// is never found again from or to a name with a digit in it, unless the
// names differ in case or spacing alone; nor when the one edit falls in a
// word too short for it (the edit is at most one RefindShare-th of the
// word, as of the name). The radio "Deliver on 12 May" gone and "Deliver
// on 19 May" in its place hands over, the action run on nothing; "Collect
// in store", now "Collect in-store", is still found. (Review of roadmap
// 12.2, finding 3.)
func TestInv_OneEditInANumberIsNeverARename(t *testing.T) {
	for _, c := range []struct {
		a, b string
		ok   bool
	}{
		{"Deliver on 12 May", "Deliver on 19 May", false}, {"Size 8", "Size 9", false}, {"Tip 10%", "Tip 20%", false}, {"Size 1", "Size 10", false},
		{"Pay in 3 months", "Pay in 6 months", false}, {"Year 2026", "Year 2027", false}, {"Address line 1", "Address line 1:", false}, {"Ends 21:00", "Ends 12:00", false},
		{"Row A", "Row B", false}, {"Plan A", "Plan B", false}, {"Size S", "Size M", false}, {"Mr Smith", "Mrs Smith", false}, {"Gate C", "Gate CC", false},
		{"Collect in store", "Collect in-store", true}, {"Email", "E-mail", true}, {"ZIP", "ZIP:", true}, {"Your name", "Your name:", true}, {"Adress line", "Address line", true},
	} {
		if got := unsure(fold(c.a), fold(c.b)) == ""; got != c.ok {
			t.Errorf("%q, now %q: may be found again %v", c.a, c.b, got)
		}
	}
	page := `- generic [ref=e1]:
  - heading "Delivery" [level=1] [ref=e2]
  - generic [ref=e3]:
    - radio "Deliver on 12 May" [ref=e4]
    - radio "Collect in store" [ref=e5]
    - textbox "Notes" [ref=e6]
    - button "Continue" [ref=e7]`
	red := newRedactor(nil)
	tol := &tolerance{on: true, red: red}
	for _, c := range []struct {
		ref, from, to string
		found         bool
	}{{"e4", "Deliver on 12 May", "Deliver on 19 May", false}, {"e5", "Collect in store", "Collect in-store", true}, {"e4", "Deliver on 12 May", "DELIVER ON 12 MAY", true}} {
		l, _ := locatorOf(page, c.ref, red)
		st := near(ScriptStep{Tool: "browser_click", Targets: []Locator{l}}, []byte(`{"target":"`+c.ref+`"}`), page, red)
		targets, found, why := tol.fit(st, strings.Replace(page, c.from, c.to, 1))
		if c.found != (why == "" && len(found) == 1 && targets[0].Name == c.to) || !c.found && !strings.Contains(why, "number") {
			t.Errorf("%q, now %q: %v %+v %q", c.from, c.to, targets, found, why)
		}
	}
}

// TestInv_TypingIsRefusedOnceItCouldNotBeHidden: a wheel keeps a bounded
// number of runs typed (maxTyped). With no room left for another, a key
// that edits (a character, Backspace, Delete) and a paste are refused
// before they reach the browser (this wheel has none to reach), rather
// than typed and left unhidden; a field tabbed through again takes no
// room; and what was pasted is given with what was typed, to hide. (Review
// of roadmap 12.3, finding 4: a run past the bound was dropped silently,
// and shown.)
func TestInv_TypingIsRefusedOnceItCouldNotBeHidden(t *testing.T) {
	w := &Wheel{done: make(chan struct{})}
	for i := 0; i < 3; i++ { // the same field's value, ended three times
		w.cur, w.run = "hunter2!", []rune("r2!")
		w.endRun()
	}
	if len(w.typed) != 1 {
		t.Errorf("a field tabbed through again is kept %d times", len(w.typed))
	}
	for i := 0; len(w.typed)+2 <= maxTyped; i++ {
		w.run = []rune(fmt.Sprintf("run-%d", i))
		w.endRun()
	}
	for name, err := range map[string]error{"a character": w.Key("z"), "Backspace": w.Key("Backspace"), "Delete": w.Key("Delete"), "a paste": w.Paste("late")} {
		if !errors.Is(err, reed.ErrInvalid) {
			t.Errorf("%s with no room to hide it: %v", name, err)
		}
	}
	w.pasted = []string{"a pasted line"}
	if got := w.close(); len(got) != len(w.typed)+1 || got[0] != "hunter2!" || got[len(got)-1] != "a pasted line" {
		t.Errorf("to hide: %d things", len(got))
	}
}

// TestInv_AHumanCheckIsNamedByItsOwnElements: a page is only a check that
// you're human when a heading, a checkbox or a button of it says so, and
// it has nothing else to do: at most one other field, tick boxes counted,
// and no other button. A badge ("protected by reCAPTCHA", in a paragraph,
// a footer or a frame of its own) on a newsletter box, a thank-you page
// or a page of tick boxes stops nothing. And when no one comes to a human
// check, Claude isn't told to stop: it reads the page, and stops only if
// the check is still there. (Review of roadmap 12.3, finding 5: a badge
// in a footer paused ordinary small pages, and a step that had already
// sent its form could end as stopped.)
func TestInv_AHumanCheckIsNamedByItsOwnElements(t *testing.T) {
	const badge = "This site is protected by reCAPTCHA and the Google Privacy Policy and Terms of Service apply."
	for name, c := range map[string]struct{ snap, want string }{
		"a newsletter box with a badge":  {"- generic [ref=e1]:\n  - heading \"Get our newsletter\" [level=1] [ref=e2]\n  - generic [ref=e3]:\n    - textbox \"Email\" [ref=e4]\n    - button \"Subscribe\" [ref=e5]\n  - paragraph [ref=e6]: " + badge, ""},
		"a thank-you page with a badge":  {"- generic [ref=e1]:\n  - heading \"Thank you\" [level=1] [ref=e2]\n  - paragraph [ref=e3]: We have your message and will reply within two days.\n  - contentinfo [ref=e4]:\n    - paragraph [ref=e5]: " + badge, ""},
		"tick boxes with a badge":        {"- generic [ref=e1]:\n  - heading \"Delete account\" [level=1] [ref=e2]\n  - checkbox \"Yes, delete everything\" [ref=e3]\n  - checkbox \"Also unsubscribe me\" [ref=e4]\n  - button \"Delete\" [ref=e5]\n  - paragraph [ref=e6]: protected by hCaptcha", ""},
		"a badge in a frame of its own":  {"- generic [ref=e1]:\n  - heading \"Thank you\" [level=1] [ref=e2]\n  - iframe [ref=e3]:\n    - generic [ref=f1e2]:\n      - text: protected by reCAPTCHA\n      - link \"Privacy\" [ref=f1e3]\n      - link \"Terms\" [ref=f1e4]", ""},
		"a page that says it in passing": {"- generic [ref=e1]:\n  - heading \"Thank you\" [level=1] [ref=e2]\n  - paragraph [ref=e3]: We may ask you to verify you are human next time.", ""},
		"a box and a check and a button": {"- textbox \"Email\" [ref=e2]\n- checkbox \"I'm not a robot\" [ref=e3]\n- button \"Subscribe\" [ref=e4]", ""},
		"two tick boxes and a check":     {"- checkbox \"Yes\" [ref=e2]\n- checkbox \"No\" [ref=e3]\n- checkbox \"I'm not a robot\" [ref=e4]", ""},
		"a heading says so":              {"- generic [ref=e1]:\n  - heading \"Verify you are human\" [level=1] [ref=e2]\n  - paragraph [ref=e3]: example.org needs to review the security of your connection.", RuleHumanCheck},
		"a tick box in a frame says so":  {"- generic [ref=e1]:\n  - heading \"Just a moment...\" [level=1] [ref=e2]\n  - iframe [ref=e3]:\n    - checkbox \"Verify you are human\" [ref=f1e2]\n    - link \"Privacy\" [ref=f1e3]", RuleHumanCheck},
		"a button says so":               {"- heading \"Before we continue\" [level=1] [ref=e2]\n- button \"Press & Hold\" [ref=e3]", RuleHumanCheck},
		"a heading names the CAPTCHA":    {"- heading \"reCAPTCHA\" [level=2] [ref=e2]\n- textbox \"Type the characters you see\" [ref=e3]", RuleHumanCheck},
		"a heading, checking":            {"- heading \"Checking your browser before accessing example.org\" [level=1] [ref=e2]", RuleHumanCheck},
	} {
		if got := pageRule(c.snap); got != c.want {
			t.Errorf("%s: rule %q, want %q", name, got, c.want)
		}
	}
	noOne := func(rule string) string {
		return HandOver{By: ByRule, Rule: rule, Reason: RuleReasons[rule], Ended: HandOverNoOne}.told(ConfirmTimeout, func() string { return "" }, nil)
	}
	if told := noOne(RuleHumanCheck); strings.Contains(told, "took the wheel within 30m0s. Stop") || !strings.Contains(told, "browser_snapshot") || !strings.Contains(told, "carry on") {
		t.Errorf("no one came to a human check, and Claude is told: %s", told)
	}
	for _, rule := range []string{RulePassword, RuleCode} {
		if told := noOne(rule); !strings.HasSuffix(told, "Stop and say what the person needs to do.") {
			t.Errorf("no one came to %s, and Claude is told: %s", rule, told)
		}
	}
}

// TestInv_AnElementTheStepAlreadyActsOnIsNeverTakenForAnother: when one
// of an action's elements is gone, the element taken for it is never one
// the same action already acts on. With two forms that read alike but for
// a name one edit apart ("Email" in one, "E-mail" in the other), and the
// first form gone, the second form is, line for line, the first under a
// new name: without this rule the action would fill the one box twice.
// (Review of roadmap 12.2, finding 6: the rule had no test, and was
// thought unreachable. It is reached when the other element sits in
// another form.)
func TestInv_AnElementTheStepAlreadyActsOnIsNeverTakenForAnother(t *testing.T) {
	page := `- generic [ref=e1]:
  - generic [ref=e2]:
    - textbox "Email" [ref=e3]
    - button "Join" [ref=e4]
  - generic [ref=e5]:
    - textbox "E-mail" [ref=e6]
    - button "Join" [ref=e7]`
	red := newRedactor(nil)
	first, _ := locatorOf(page, "e3", red)
	second, _ := locatorOf(page, "e6", red)
	st := near(ScriptStep{Tool: "browser_fill_form", Targets: []Locator{first, second}}, []byte(`{"fields":[{"target":"e3"},{"target":"e6"}]}`), page, red)
	if len(st.Regions) != 2 || len(st.Places) != 2 {
		t.Fatalf("recorded as %+v %+v", st.Regions, st.Places)
	}
	tol := &tolerance{on: true, red: red}
	gone := strings.Replace(page, "  - generic [ref=e2]:\n    - textbox \"Email\" [ref=e3]\n    - button \"Join\" [ref=e4]\n", "", 1)
	targets, found, why := tol.fit(st, gone)
	if !strings.Contains(why, "the step already acts on it") {
		t.Errorf("the first form gone: %v %+v %q", targets, found, why)
	}
}
