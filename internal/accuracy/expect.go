package accuracy

import (
	"bufio"
	"fmt"
	"slices"
	"strings"
)

// Expected is a hand-written list of facts for one fixture.
//
//	categories: subnet finding        the categories checked; others are ignored
//	finding aws_x.y rule high         a fact that must be reported
//	?route aws_x.y * endpoint         may or may not be reported ("*" matches one word)
//	!fact -- reason                   a known miss: expected, not reported yet
//	~fact -- reason                   a known false alarm: reported, but wrong
type Expected struct {
	Categories []string
	Required   []string
	Optional   []string
	KnownMiss  map[string]string
	KnownFalse map[string]string
}

// ParseExpected reads an expected list.
func ParseExpected(text string) (*Expected, error) {
	e := &Expected{KnownMiss: map[string]string{}, KnownFalse: map[string]string{}}
	sc := bufio.NewScanner(strings.NewReader(text))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "categories:"); ok {
			e.Categories = strings.Fields(rest)
			continue
		}
		fact, reason, _ := strings.Cut(line, " -- ")
		fact = strings.Join(strings.Fields(fact), " ")
		switch fact[0] {
		case '?':
			e.Optional = append(e.Optional, fact[1:])
		case '!', '~':
			if strings.TrimSpace(reason) == "" {
				return nil, fmt.Errorf("line %d: a known miss or false alarm needs a reason after \" -- \"", n)
			}
			if fact[0] == '!' {
				e.KnownMiss[fact[1:]] = strings.TrimSpace(reason)
			} else {
				e.KnownFalse[fact[1:]] = strings.TrimSpace(reason)
			}
		default:
			e.Required = append(e.Required, fact)
		}
	}
	if len(e.Categories) == 0 {
		return nil, fmt.Errorf("no categories: line")
	}
	for _, f := range append(append([]string{}, e.Required...), e.Optional...) {
		if !slices.Contains(e.Categories, category(f)) {
			return nil, fmt.Errorf("%q is not in a listed category", f)
		}
	}
	return e, sc.Err()
}

func category(fact string) string {
	c, _, _ := strings.Cut(fact, " ")
	return c
}

// Result compares the reported facts with the expected ones.
type Result struct {
	Fixture string
	// Found are expected facts that were reported.
	Found []string
	// Missed are expected facts that weren't; Reasons holds the known ones' reasons.
	Missed []string
	// FalseAlarms are reported facts that weren't expected.
	FalseAlarms []string
	Reasons     map[string]string
	// Stale are known misses that are now found, and known false alarms no longer reported:
	// the expected list should be updated.
	Stale []string
}

// Unexplained returns the misses and false alarms that have no recorded reason.
func (r Result) Unexplained() []string {
	var out []string
	for _, f := range append(append([]string{}, r.Missed...), r.FalseAlarms...) {
		if r.Reasons[f] == "" {
			out = append(out, f)
		}
	}
	return out
}

// Compare checks reported facts against the expected list, in its categories only.
func Compare(fixture string, e *Expected, reported []string) Result {
	res := Result{Fixture: fixture, Reasons: map[string]string{}}
	got := map[string]bool{}
	for _, f := range reported {
		if slices.Contains(e.Categories, category(f)) {
			got[f] = true
		}
	}
	for _, f := range e.Required {
		if got[f] {
			res.Found = append(res.Found, f)
		} else {
			res.Missed = append(res.Missed, f)
		}
	}
	for f, why := range e.KnownMiss {
		if got[f] {
			res.Found = append(res.Found, f)
			res.Stale = append(res.Stale, "!"+f)
		} else {
			res.Missed = append(res.Missed, f)
			res.Reasons[f] = why
		}
	}
	for f := range got {
		if slices.Contains(e.Required, f) || e.KnownMiss[f] != "" || matchesAny(f, e.Optional) {
			continue
		}
		res.FalseAlarms = append(res.FalseAlarms, f)
		if why := e.KnownFalse[f]; why != "" {
			res.Reasons[f] = why
		}
	}
	for f := range e.KnownFalse {
		if !got[f] {
			res.Stale = append(res.Stale, "~"+f)
		}
	}
	slices.Sort(res.Found)
	slices.Sort(res.Missed)
	slices.Sort(res.FalseAlarms)
	slices.Sort(res.Stale)
	return res
}

func matchesAny(fact string, patterns []string) bool {
	words := strings.Fields(fact)
	for _, p := range patterns {
		pw := strings.Fields(p)
		if len(pw) != len(words) {
			continue
		}
		ok := true
		for i := range pw {
			if pw[i] != "*" && pw[i] != words[i] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func contains(list []string, s string) bool { return slices.Contains(list, s) }
