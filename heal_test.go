package pirn_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// What an act step's replay does with a page that changed a little
// (roadmap 12.2). The rules themselves are tested in heal_internal_test.go.

// TestInv_ReplayHandOverNamesWhatChanged: a page that gained one line
// since it was recorded hands over naming that line, in the record and in
// what Claude is told, and not the line after it, which only moved down.
// (Roadmap 12.2: line by line, the reason was `"- button \"Next\"" is now
// "- generic: 1"`.)
func TestInv_ReplayHandOverNamesWhatChanged(t *testing.T) {
	prev := recorded(t)
	t.Setenv("FAKE_PAGE_CHANGES", "1")
	api := newActAPI(t, finished)
	a, _ := newAct(t, api)
	a.Script = from(prev, nil)
	res, err := a.Run(context.Background(), signUp)
	if err != nil {
		t.Fatal(err)
	}
	rp := res.Replay
	if rp == nil || !rp.HandedOver || rp.At != 1 || !strings.Contains(rp.Why, `it now has "- generic: 1"`) || strings.Contains(rp.Why, "button") {
		t.Fatalf("replay: %+v", rp)
	}
	var told string
	json.Unmarshal(must(json.Marshal(api.reqs[0]["messages"].([]any)[0].(map[string]any)["content"].([]any)[0].(map[string]any)["text"])), &told)
	if !strings.Contains(told, `because the page differs from the one recorded: it now has "- generic: 1".`) {
		t.Errorf("Claude was told: %s", told)
	}
}
