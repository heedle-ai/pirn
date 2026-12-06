package pirn_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/heedle-ai/pirn"
	"github.com/heedle-ai/reed"
)

// Guards for the findings of the independent review of roadmap 12.2 and
// 12.3 (rule 8) that need a whole act step. Those on outlines alone are in
// review12_internal_test.go.

// TestInv_APasteNeverUnhidesWhatIsTypedNext: what a person pastes is kept
// apart from what they type, so a paste of many lines leaves room for the
// runs typed after it: pasted lines to the bound (MaxPastedLines with the
// text whole) are each hidden one by one, and what is typed next is
// hidden too, in the record and in everything Claude is sent, though its
// field is gone by hand back. A paste with more lines than can be hidden
// one by one is refused before it reaches the browser, never taken and
// half hidden. (Review of roadmap 12.3, finding 4: a 250-line paste filled
// the list of runs, and what was typed next reached Claude and the
// record.)
func TestInv_APasteNeverUnhidesWhatIsTypedNext(t *testing.T) {
	list := func(n int) string {
		var lines []string
		for i := 0; i < n; i++ {
			lines = append(lines, fmt.Sprintf("item-%d-x", i))
		}
		return strings.Join(lines, "\n")
	}
	echo := filepath.Join(t.TempDir(), "echo")
	t.Setenv("FAKE_ECHO_FILE", echo)
	api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", askPerson), actTurn("tool_use", look), finished)
	a, b := newAct(t, api)
	driver(t, &a, func(w *pirn.Wheel) {
		if err := w.Click(100, 200); err != nil {
			t.Error(err)
		}
		before := strings.Count(codes(t, b), "input")
		if err := w.Paste(list(250)); !errors.Is(err, reed.ErrInvalid) {
			t.Errorf("a paste of 250 lines: %v", err)
		}
		if n := strings.Count(codes(t, b), "input"); n != before {
			t.Error("a paste refused for its lines reached the browser")
		}
		if err := w.Paste(list(pirn.MaxPastedLines - 1)); err != nil {
			t.Errorf("a paste of %d lines: %v", pirn.MaxPastedLines-1, err)
		}
		if err := w.Paste("one more"); !errors.Is(err, reed.ErrInvalid) {
			t.Errorf("a paste past what one hand-over hides: %v", err)
		}
		w.Key("Tab")
		for _, k := range "zebra-9931" {
			if err := w.Key(string(k)); err != nil {
				t.Error(err)
			}
		}
		w.Key("Enter")
		// The next page shows what was typed, and the last pasted line alone.
		os.WriteFile(echo, []byte(fmt.Sprintf("- heading \"Signed in as zebra-9931\" [ref=e20]\n- text: item-%d-x\n- text: one more", pirn.MaxPastedLines-2)), 0o644)
		w.HandBack()
	})
	res, err := a.Run(context.Background(), signUp)
	if err != nil || res.Ended != pirn.EndedFinished {
		t.Fatalf("%v %s: %s", err, res.Ended, did(res))
	}
	out, _ := json.Marshal(res)
	sent, _ := json.Marshal(api.reqs)
	for where, text := range map[string]string{"the record": string(out), "Claude's requests": string(sent)} {
		for _, typed := range []string{"zebra-9931", fmt.Sprintf("item-%d-x", pirn.MaxPastedLines-2)} {
			if strings.Contains(text, typed) {
				t.Errorf("%q is in %s", typed, where)
			}
		}
		if !strings.Contains(text, "one more") {
			t.Errorf("the refused paste, which reached no field, is hidden in %s", where)
		}
	}
}
