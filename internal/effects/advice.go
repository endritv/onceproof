package effects

import (
	"fmt"
	"strings"
)

// Compare exact targets before dropping queries and grouping generated IDs.
// Keep the keys and targets local to the tally. Reports only need the advice.
type keyUse struct {
	target, key string

	repeated, mixedTargets, differentKeys, missing, ignored bool
}

func (u *keyUse) record(target, key string, ignored bool) {
	if u.target == "" {
		u.target, u.key = target, key
	} else {
		u.repeated = true
		u.mixedTargets = u.mixedTargets || u.target != target
		u.differentKeys = u.differentKeys || u.key != key
	}
	u.missing = u.missing || key == ""
	u.ignored = u.ignored || ignored
}

const missingKey = "A write was missing a usable Idempotency-Key."
const checkTarget = "Check the intended targets and the provider ledger. One report name can cover several writes."

func (u keyUse) advice() string {
	switch {
	case u.ignored:
		prefix := ""
		if u.missing {
			prefix = missingKey + " "
		} else if u.repeated && !u.differentKeys && !u.mixedTargets {
			prefix = "The same key was sent more than once. "
		}
		return prefix + "IgnoreKeys models a provider that ignores the header. Check what it accepted before retrying."
	case u.mixedTargets:
		return checkTarget
	case u.missing:
		return missingKey
	case u.differentKeys:
		return "The same target received different keys. For retries of one operation, reuse its key if the provider honours it."
	default:
		return checkTarget
	}
}

func (l *RequestLog) Repeats(normal, replay map[string]int, allowed map[string]bool) []Repeat {
	repeats := Compare(normal, replay, allowed)
	if l != nil {
		for i, r := range repeats {
			repeats[i].hint = l.hints[r.Effect]
			if strings.HasSuffix(r.Effect, "/...") && strings.Contains(r.Effect, RequestMark) {
				repeats[i].hint = checkTarget
			}
		}
	}
	return repeats
}

func (r Repeat) String() string {
	line := fmt.Sprintf("%s   expected %d, got %d", r.Effect, r.Want, r.Got)
	if r.hint != "" {
		line += "\n    " + r.hint
	}
	return line
}
