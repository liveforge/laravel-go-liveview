package live

import (
	"fmt"
	"regexp"
	"strings"
)

// Scoped slots, as Vue's: a slot that takes a value names what it
// passes (slotProp), and the caller's slot tag takes them with v-slot:
//
//	<slot:column label="Name" v-slot="{ row }">{{ row.Name }}</slot:column>
//	<slot:column label="#" v-slot="{ index }">{{ index + 1 }}</slot:column>
//	<slot:column label="Level" v-slot="{ row: level }">{{ level.Level }}</slot:column>
//	<slot:column label="Name" v-slot="cell">{{ cell.Row.Name }}</slot:column>
//
// The names are variables in the tag's content, not in its attributes.

// vslotBinding is one name a v-slot takes: the slot's prop, and the
// variable the content reads it as (without $).
type vslotBinding struct{ prop, name string }

var (
	vslotName = regexp.MustCompile(`^\$?([A-Za-z_]\w*)$`)
	vslotProp = regexp.MustCompile(`^[A-Za-z_][\w-]*$`)
)

// parseVSlot reads a v-slot value: { a, b: c } names props, and x takes
// the value whole (whole is then x, without $).
func parseVSlot(v string) (whole string, binds []vslotBinding, err error) {
	v = strings.TrimSpace(v)
	if m := vslotName.FindStringSubmatch(v); m != nil {
		return m[1], nil, nil
	}
	inner, ok := strings.CutPrefix(v, "{")
	if inner, ok = strings.CutSuffix(inner, "}"); !ok {
		return "", nil, fmt.Errorf(`write v-slot="{ row }" to take the slot's props by name, or v-slot="cell" to take them whole`)
	}
	seen := map[string]bool{}
	for part := range strings.SplitSeq(inner, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		prop, name, renamed := strings.Cut(part, ":")
		prop, name = strings.TrimSpace(prop), strings.TrimSpace(name)
		if !renamed {
			name = prop
		}
		m := vslotName.FindStringSubmatch(name)
		if !vslotProp.MatchString(prop) || m == nil {
			return "", nil, fmt.Errorf("v-slot: %q isn't a prop's name, or prop: name", part)
		}
		if seen[m[1]] {
			return "", nil, fmt.Errorf("v-slot: %s is named twice", m[1])
		}
		seen[m[1]] = true
		binds = append(binds, vslotBinding{prop: prop, name: m[1]})
	}
	if len(binds) == 0 {
		return "", nil, fmt.Errorf(`v-slot="{ }" names no props; name one, as v-slot="{ row }"`)
	}
	return "", binds, nil
}

// vslotVars are the variables a v-slot value declares, without $.
func vslotVars(v string) []string {
	whole, binds, err := parseVSlot(v)
	if err != nil {
		return nil
	}
	if whole != "" {
		return []string{whole}
	}
	out := make([]string, len(binds))
	for i, b := range binds {
		out[i] = b.name
	}
	return out
}

// templateVSlot is a v-slot value with its variables written as the
// template language's ($level), as the compiler reads it.
func templateVSlot(v string) string {
	whole, binds, err := parseVSlot(v)
	if err != nil {
		return v // the compiler reports it
	}
	if whole != "" {
		return "$" + whole
	}
	parts := make([]string, len(binds))
	for i, b := range binds {
		parts[i] = b.prop + ": $" + b.name
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}
