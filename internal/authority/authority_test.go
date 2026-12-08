package authority_test

import (
	"testing"

	"github.com/yv1ing/SafeAgent/internal/authority"
)

func TestAttenuateOnlyNarrows(t *testing.T) {
	parent := []string{"read_file", "send_email", "shell"}
	kept := authority.Attenuate(parent, []string{"shell", "payment", "read_file"})
	if len(kept) != 2 || kept[0] != "shell" || kept[1] != "read_file" {
		t.Fatalf("attenuated=%v", kept)
	}
	if authority.Allows(kept, "payment") || !authority.Allows(parent, "send_email") {
		t.Fatal("capability check disagreed with the attenuated set")
	}
}

func TestAttenuateOfAnEmptyParentGrantsNothing(t *testing.T) {
	if kept := authority.Attenuate(nil, []string{"read_file"}); len(kept) != 0 {
		t.Fatalf("attenuated=%v", kept)
	}
}
