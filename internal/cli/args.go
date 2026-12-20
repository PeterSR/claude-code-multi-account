package cli

import (
	"fmt"
	"strings"
)

// parsed is the result of parseArgs.
type parsed struct {
	Pos   []string
	Bools map[string]bool
	Strs  map[string]string
	// Rest is everything after a literal "--".
	Rest    []string
	HasRest bool
}

// parseArgs splits args into positionals and flags, flags allowed anywhere before "--". boolFlags
// and strFlags list the accepted flag names without dashes.
func parseArgs(args []string, boolFlags, strFlags []string) (*parsed, error) {
	p := &parsed{Bools: map[string]bool{}, Strs: map[string]string{}}
	isBool := map[string]bool{}
	for _, f := range boolFlags {
		isBool[f] = true
	}
	isStr := map[string]bool{}
	for _, f := range strFlags {
		isStr[f] = true
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			p.HasRest = true
			p.Rest = append([]string{}, args[i+1:]...)
			return p, nil
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			p.Pos = append(p.Pos, a)
			continue
		}
		name := strings.TrimLeft(a, "-")
		val, hasVal := "", false
		if k, v, ok := strings.Cut(name, "="); ok {
			name, val, hasVal = k, v, true
		}
		switch {
		case isBool[name]:
			if hasVal {
				return nil, fmt.Errorf("flag --%s takes no value", name)
			}
			p.Bools[name] = true
		case isStr[name]:
			if !hasVal {
				if i+1 >= len(args) {
					return nil, fmt.Errorf("flag --%s needs a value", name)
				}
				i++
				val = args[i]
			}
			p.Strs[name] = val
		default:
			return nil, fmt.Errorf("unknown flag %s", a)
		}
	}
	return p, nil
}
