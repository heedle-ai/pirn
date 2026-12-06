package pirn

// When in doubt, hand over: what a tolerant replay (heal.go, roadmap 12.2)
// refuses to take on trust since the independent review of roadmap 12
// found it acting on the wrong element. Each is a fixed rule on the
// page's outline that only ever makes a replay hand over.

import (
	"fmt"
	"strings"
	"unicode"
)

// alike says why the element l names can't be told from another that
// reads the same, or "": l counts among several (Nth), the page the step
// recorded had another element of that role and name (as far as the step
// kept its outline), or the page has another now. Found by role and name,
// such an element is "the second Quantity on the page", and which row that
// is changes when a row is added or goes, though its own block stays line
// for line the one recorded (review of roadmap 12.2, finding 1).
func (t *tolerance) alike(st ScriptStep, l Locator, snap string) string {
	was, now := 0, 0
	for _, line := range strings.Split(st.Outline, "\n") {
		if n, ok := nodeOf(line); ok && n.role == l.Role && n.name == l.Name {
			was++
		}
	}
	for _, e := range elements(snap) {
		if e.role == l.Role && t.red.text(e.name) == l.Name {
			now++
		}
	}
	switch {
	case l.Nth != 0 || was > 1:
		return fmt.Sprintf("%s read like another element of the recorded page, and a replay never chooses among elements that read alike", l)
	case now > 1:
		return fmt.Sprintf("%s reads like another element of the page, and a replay never chooses among elements that read alike", l)
	}
	return ""
}

// alone says whether l is the only element of its role and name on the
// page snapshot shows: only such an element keeps its form (near).
func alone(snapshot string, l Locator, red redactor) bool {
	n := 0
	for _, e := range elements(snapshot) {
		if e.role == l.Role && red.text(e.name) == l.Name {
			n++
		}
	}
	return n == 1
}

// unsure says why a name one edit from the recorded one (a and b, folded)
// may still be another element's, or "". One edit is a typo mended, a
// colon or a hyphen; but in a number it is another date, size or amount
// ("Deliver on 12 May" and "Deliver on 19 May", "Tip 10%" and "Tip 20%"),
// so a name with a digit in it is never found again by an edit; and in a
// word of a letter or two it is another row, seat or title ("Row A" and
// "Row B", "Mr Smith" and "Mrs Smith"), so the edit must be at most one
// RefindShare-th of the word it falls in, as it must be of the whole name
// (review of roadmap 12, finding 3).
func unsure(a, b string) string {
	if strings.IndexFunc(a+b, unicode.IsDigit) >= 0 {
		return "has a number in it, or the recorded name has, and one edit in a number makes another date, size or amount"
	}
	wa, wb := strings.Fields(a), strings.Fields(b)
	for i := 0; len(wa) == len(wb) && i < len(wa); i++ {
		if wa[i] != wb[i] && RefindShare > max(len([]rune(wa[i])), len([]rune(wb[i]))) {
			return fmt.Sprintf("differs from the recorded name in a word too short for one edit (%q)", wb[i])
		}
	}
	return ""
}
