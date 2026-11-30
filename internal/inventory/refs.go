package inventory

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	tfjson "github.com/hashicorp/terraform-json"
)

// In a plan, IDs and ARNs of resources that don't exist yet are unknown, so attribute values
// can't say which subnet an instance goes in or which security group a rule belongs to. The
// configuration still does: each attribute's references name the resources it uses. These
// helpers turn those references into resource instances, attribute by attribute, so the
// explorers can fall back to them when a value is unknown.

// recordAttrRefs stores, on every instance of the configuration resource cr in module path,
// the instances each attribute refers to.
func (b *builder) recordAttrRefs(idx *configIndex, path string, cr *tfjson.ConfigResource) {
	from := joinModule(path, cr.Address)
	attrs := map[string][]string{}
	collectAttrRefs(cr.Expressions, "", attrs)
	for _, src := range b.byConfig[from] {
		for attr, refs := range attrs {
			targets := b.attrTargets(idx, path, src, refs)
			if len(targets) == 0 {
				continue
			}
			if src.refs == nil {
				src.refs = map[string][]string{}
			}
			src.refs[attr] = targets
		}
	}
}

// collectAttrRefs gathers the references of each attribute; a nested block's attributes are
// stored as "block.attr" and also under "block".
func collectAttrRefs(exprs map[string]*tfjson.Expression, prefix string, out map[string][]string) {
	for name, e := range exprs {
		if e == nil || e.ExpressionData == nil {
			continue
		}
		key := name
		if prefix != "" {
			key = prefix + "." + name
		}
		out[key] = append(out[key], e.References...)
		if prefix != "" {
			out[prefix] = append(out[prefix], e.References...)
		}
		for _, block := range e.NestedBlocks {
			collectAttrRefs(block, key, out)
		}
	}
}

var refIndex = regexp.MustCompile(`^([^\[]+)\[(\d+|"(?:[^"\\]|\\.)*")\]`)

// attrTargets resolves one attribute's references to instances. An explicit index
// (aws_subnet.public[0], or module.net.subnet_ids[0] through a splat output) picks that
// instance. count.index or each.key picks the instance with the referring instance's own key.
// Otherwise every instance of the referenced resource counts.
func (b *builder) attrTargets(idx *configIndex, path string, src *Resource, refs []string) []string {
	sameKey := false
	for _, r := range refs {
		if r == "count.index" || strings.HasPrefix(r, "each.") {
			sameKey = true
		}
	}
	// Terraform also lists every shorter form of a reference (module.net for
	// module.net.subnet_ids, aws_subnet.a for aws_subnet.a[0]); the shorter ones would match
	// too much, so only the longest of each is kept. Indexed references go first.
	var sorted []string
	for _, r := range refs {
		if !hasLonger(r, refs) {
			sorted = append(sorted, r)
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		return strings.Contains(sorted[i], "[") && !strings.Contains(sorted[j], "[")
	})
	chosen := map[string][]string{} // configuration address to instances
	exact := map[string]bool{}
	for _, ref := range sorted {
		if ref == "count.index" || strings.HasPrefix(ref, "each.") || strings.HasPrefix(ref, "path.") {
			continue
		}
		key := ""
		if m := refIndex.FindStringSubmatch(ref); m != nil {
			key = strings.Trim(m[2], `"`)
		}
		for _, t := range idx.resolve(path, ref, 0) {
			if exact[t] {
				continue
			}
			instances := b.byConfig[t]
			switch {
			case key != "":
				if pick := withKey(instances, key); pick != nil {
					chosen[t], exact[t] = []string{pick.Address}, true
				}
			case sameKey && src.Index != nil:
				if pick := withKey(instances, indexKey(src.Index)); pick != nil {
					chosen[t], exact[t] = []string{pick.Address}, true
					continue
				}
				fallthrough
			default:
				if _, seen := chosen[t]; !seen {
					for _, in := range instances {
						chosen[t] = append(chosen[t], in.Address)
					}
				}
			}
		}
	}
	var out []string
	for _, list := range chosen {
		for _, a := range list {
			if a != src.Address {
				out = appendUnique(out, a)
			}
		}
	}
	sort.Strings(out)
	return out
}

// hasLonger reports whether another reference extends ref with an attribute or an index.
func hasLonger(ref string, refs []string) bool {
	for _, other := range refs {
		if len(other) > len(ref) && strings.HasPrefix(other, ref) && (other[len(ref)] == '.' || other[len(ref)] == '[') {
			return true
		}
	}
	return false
}

func withKey(instances []*Resource, key string) *Resource {
	for _, in := range instances {
		if in.Index != nil && indexKey(in.Index) == key {
			return in
		}
	}
	return nil
}

func indexKey(v any) string {
	if f, ok := v.(float64); ok {
		return fmt.Sprintf("%d", int64(f))
	}
	return fmt.Sprint(v)
}

// refsOfType returns the instances r's attribute refers to whose type starts with prefix.
func refsOfType(r *Resource, attr, prefix string, types map[string]string) []string {
	var out []string
	for _, a := range r.refs[attr] {
		if strings.HasPrefix(types[a], prefix) {
			out = append(out, a)
		}
	}
	return out
}
