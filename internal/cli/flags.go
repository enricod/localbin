// Package cli contiene piccoli helper condivisi dai sottocomandi.
package cli

import "flag"

// ParseInterspersed analizza args permettendo di mescolare opzioni e
// argomenti posizionali (es. "src dst -mode move"), cosa che flag.Parse
// da solo non consente. Restituisce gli argomenti posizionali in ordine.
func ParseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return pos, nil
		}
		// Dopo "--" tutto è posizionale.
		if len(args) > 0 && len(rest) < len(args) && args[len(args)-len(rest)-1] == "--" {
			return append(pos, rest...), nil
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
}
