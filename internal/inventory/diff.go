package inventory

import (
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// maxChanges caps the attribute changes kept for one resource.
const maxChanges = 300

// Change kinds.
const (
	ChangeUpdate = "update"
	ChangeAdd    = "add"
	ChangeRemove = "remove"
)

// Change is one attribute a plan changes. Before and After are display values: sensitive values,
// unknown values and credentials are already replaced with placeholders. Whether something
// changed is decided on the real values, so a changed secret still shows as a change.
type Change struct {
	Path              string `json:"path"`
	Kind              string `json:"kind"`
	Before            any    `json:"before,omitempty"`
	After             any    `json:"after,omitempty"`
	ForcesReplacement bool   `json:"forces_replacement,omitempty"`
}

type pathStep struct {
	key   string
	index int
	isIdx bool
}

type leaf struct {
	steps []pathStep
	value any
}

// diffValues lists what changes between before and after. rawBefore and rawAfter decide what
// changed; shownBefore and shownAfter (the masked trees) are what is displayed.
func diffValues(rawBefore, rawAfter, shownBefore, shownAfter any, replacePaths []any) ([]Change, int) {
	before := flatten(shownBefore)
	after := flatten(shownAfter)
	keys := map[string]bool{}
	for k := range before {
		keys[k] = true
	}
	for k := range after {
		keys[k] = true
	}
	ordered := make([]string, 0, len(keys))
	for k := range keys {
		ordered = append(ordered, k)
	}
	sort.Strings(ordered)

	// When a value is a leaf on one side and an object or list on the other (an object that
	// becomes "(known after apply)", say), show one change for the whole value.
	collapse := map[string]bool{}
	for _, side := range []struct{ leaves, other map[string]leaf }{{before, after}, {after, before}} {
		for k := range side.leaves {
			for o := range side.other {
				if strings.HasPrefix(o, k+".") || strings.HasPrefix(o, k+"[") {
					collapse[k] = true
					break
				}
			}
		}
	}
	under := func(p string) bool {
		for c := range collapse {
			if strings.HasPrefix(p, c+".") || strings.HasPrefix(p, c+"[") {
				return true
			}
		}
		return false
	}

	forces := replacePathSet(replacePaths)
	var out []Change
	truncated := 0
	for _, p := range ordered {
		if under(p) {
			continue
		}
		b, inBefore := before[p]
		a, inAfter := after[p]
		if collapse[p] {
			steps := a.steps
			if !inAfter {
				steps = b.steps
			}
			b = leaf{steps: steps, value: lookup(shownBefore, steps)}
			a = leaf{steps: steps, value: lookup(shownAfter, steps)}
			inBefore, inAfter = true, true
		}
		var steps []pathStep
		if inAfter {
			steps = a.steps
		} else {
			steps = b.steps
		}
		unknown := inAfter && a.value == UnknownPlaceholder
		if !unknown && reflect.DeepEqual(lookup(rawBefore, steps), lookup(rawAfter, steps)) {
			continue
		}
		if !inBefore && inAfter && a.value == nil {
			continue // an attribute that appears as null isn't a change worth showing
		}
		if inBefore && !inAfter && b.value == nil {
			continue
		}
		c := Change{Path: p, Kind: ChangeUpdate, ForcesReplacement: forcedBy(p, forces)}
		switch {
		case !inBefore:
			c.Kind = ChangeAdd
			c.After = a.value
		case !inAfter:
			c.Kind = ChangeRemove
			c.Before = b.value
		default:
			c.Before, c.After = b.value, a.value
		}
		if len(out) >= maxChanges {
			truncated++
			continue
		}
		out = append(out, c)
	}
	return out, truncated
}

// flatten turns a value tree into leaves keyed by path ("tags.app", "rule[0].port"). Empty maps
// and lists are leaves too, so adding the first element shows as a change.
func flatten(v any) map[string]leaf {
	out := map[string]leaf{}
	var walk func(v any, steps []pathStep, depth int)
	walk = func(v any, steps []pathStep, depth int) {
		if depth > maxDepth || len(out) > 20000 {
			return
		}
		switch t := v.(type) {
		case map[string]any:
			if len(t) == 0 && len(steps) > 0 {
				out[pathString(steps)] = leaf{steps: clone(steps), value: map[string]any{}}
				return
			}
			for k, item := range t {
				walk(item, append(steps, pathStep{key: k}), depth+1)
			}
		case []any:
			if len(t) == 0 {
				out[pathString(steps)] = leaf{steps: clone(steps), value: []any{}}
				return
			}
			for i, item := range t {
				walk(item, append(steps, pathStep{index: i, isIdx: true}), depth+1)
			}
		default:
			if len(steps) > 0 {
				out[pathString(steps)] = leaf{steps: clone(steps), value: v}
			}
		}
	}
	walk(v, nil, 0)
	return out
}

func clone(steps []pathStep) []pathStep {
	return append([]pathStep(nil), steps...)
}

func pathString(steps []pathStep) string {
	var b strings.Builder
	for i, s := range steps {
		if s.isIdx {
			b.WriteString("[" + strconv.Itoa(s.index) + "]")
			continue
		}
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(s.key)
	}
	return b.String()
}

// lookup follows steps into a raw value, returning nil when the path doesn't exist.
func lookup(v any, steps []pathStep) any {
	for _, s := range steps {
		switch t := v.(type) {
		case map[string]any:
			if s.isIdx {
				return nil
			}
			v = t[s.key]
		case []any:
			if !s.isIdx || s.index >= len(t) {
				return nil
			}
			v = t[s.index]
		default:
			return nil
		}
	}
	return v
}

// replacePathSet turns Terraform's replace_paths ([["triggers_replace"], ["rule", 0, "port"]])
// into path strings.
func replacePathSet(paths []any) []string {
	var out []string
	for _, p := range paths {
		parts, ok := p.([]any)
		if !ok {
			continue
		}
		steps := make([]pathStep, 0, len(parts))
		for _, part := range parts {
			switch t := part.(type) {
			case string:
				steps = append(steps, pathStep{key: t})
			case float64:
				steps = append(steps, pathStep{index: int(t), isIdx: true})
			case int64:
				steps = append(steps, pathStep{index: int(t), isIdx: true})
			default:
				if n, err := strconv.Atoi(strings.TrimSpace(toString(t))); err == nil {
					steps = append(steps, pathStep{index: n, isIdx: true})
				}
			}
		}
		if len(steps) > 0 {
			out = append(out, pathString(steps))
		}
	}
	return out
}

func toString(v any) string {
	if s, ok := v.(interface{ String() string }); ok {
		return s.String()
	}
	return ""
}

// forcedBy reports whether path is, or is inside, one of the paths that force replacement.
func forcedBy(path string, forces []string) bool {
	for _, f := range forces {
		if path == f || strings.HasPrefix(path, f+".") || strings.HasPrefix(path, f+"[") {
			return true
		}
	}
	return false
}
