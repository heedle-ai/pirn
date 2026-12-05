package pirn

import (
	"fmt"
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
