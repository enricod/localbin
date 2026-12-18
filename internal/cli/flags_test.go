package cli

import (
	"flag"
	"slices"
	"testing"
)

func TestParseInterspersed(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	move := fs.Bool("move", false, "")
	ext := fs.String("ext", "", "")
	pos, err := ParseInterspersed(fs, []string{"src", "-move", "dst", "-ext", "ORF", "--", "-x"})
	if err != nil {
		t.Fatal(err)
	}
	if !*move || *ext != "ORF" {
		t.Errorf("flag non letti: move=%v ext=%q", *move, *ext)
	}
	if want := []string{"src", "dst", "-x"}; !slices.Equal(pos, want) {
		t.Errorf("pos = %v, want %v", pos, want)
	}
}
