package pirn

// Replay survives a page that changed a little (roadmap 12.2). A replay
// (replay.go) does a recorded action only on exactly the recorded page.
// This file says where a page really differs (the shortest edit script,
// sley.Diff), and, for a step whose program says :replay "tolerant", lets
// an action run on a page that changed somewhere else. It is fixed rules
// and plain arithmetic on the page's outline: no model, and nothing a
// page's own script answers decides in the page's favour.

import (
	"fmt"
	"strings"

	"github.com/heedle-ai/sley"
)

const (
	// MaxDiffLines bounds the changed lines a reason names: the first few
	// of the edit script, each cut at MaxDiffLine bytes, and a count of the
	// rest.
	MaxDiffLines = 6
	MaxDiffLine  = 200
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
	if want == "" {
		return "the script kept only the page's SHA-256, not its text, so it can't say where"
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
		return firstDifference(want, page)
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
		return "it differs past the part of the page the script kept"
	}
	out := strings.Join(said, "; ")
	if more > 0 {
		out += fmt.Sprintf(" (and %d more lines differ)", more)
	}
	return out
}
