package pirn_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/heedle-ai/pirn"
)

// TestInv_ToleratedActionARuleStopsAfterIsRecorded: a tolerant replay
// (roadmap 12.2) whose action ran on a page that differed, and left a page
// a rule stops the step on for a person (roadmap 12.3), still records
// that action as tolerated, and Claude, who carries on after the person,
// is told what was done on a page that differed. (The merge of 12.2 with
// 12.3: each was built without the other.)
func TestInv_ToleratedActionARuleStopsAfterIsRecorded(t *testing.T) {
	set := servePage(t, volunteer)
	a, _ := newAct(t, newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", fillName), actTurn("tool_use", next), finished))
	prev, err := a.Run(context.Background(), tolerantSignUp)
	if err != nil || len(prev.Script) != 3 {
		t.Fatalf("%v %+v", err, prev.Script)
	}
	prev = roundTrip(t, prev)
	set(elsewhere)
	t.Setenv("FAKE_OTP_ATTR", "1") // the page the click leaves asks for a one-time code
	api := newActAPI(t, actTurn("tool_use", look), finished)
	a, b := newAct(t, api)
	a.Script = from(prev, nil)
	seen, _ := taker(t, &a, never, func(w *pirn.Wheel) { w.HandBack() })
	res, err := a.Run(context.Background(), tolerantSignUp)
	if err != nil || res.Ended != pirn.EndedFinished || len(*seen) != 1 || (*seen)[0].Rule != pirn.RuleCode {
		t.Fatalf("%v %s %+v: %s", err, res.Ended, *seen, did(res))
	}
	res = roundTrip(t, res) // and it is a record ParseAct reads
	rp := res.Replay
	if rp == nil || !rp.HandedOver || rp.Replayed != 3 || rp.At != 3 || len(rp.Tolerated) != 2 || rp.Tolerated[0].At != 2 || rp.Tolerated[1].At != 3 || rp.Tolerated[1].Changed == "" {
		t.Fatalf("the record: %+v", rp)
	}
	if c := codes(t, b); strings.Count(c, "browser_fill_form") != 1 || strings.Count(c, "browser_click") != 1 {
		t.Errorf("browser %s", c)
	}
	first, _ := json.Marshal(api.reqs[0])
	for _, want := range []string{"replayed all 3 actions", "Some of that was done on a page that differed from the recorded one", "action 3 ran although", "stopped for the person by itself"} {
		if strings.Count(string(first), want) != 1 {
			t.Errorf("Claude wasn't told %q once: %s", want, first)
		}
	}
}
