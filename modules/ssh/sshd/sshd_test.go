package sshd

import (
	"slices"
	"strings"
	"testing"

	"cuelang.org/go/cue"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/moduletest"
)

// TestSeveralAllowedUsers checks that Render separates the users with spaces:
// sshd reads any other separator as part of a name, which locks everyone out.
func TestSeveralAllowedUsers(t *testing.T) {
	b := &bundle.Bundle{}
	h := modules.Host{Name: "h", Platform: bundle.Platform{Packages: bundle.Apt}}
	s := &SSHD{AllowUsers: []string{"admin", "backup"}}
	if err := s.Render(h, modules.NewBuilder(b, "sshd", map[string]string{})); err != nil {
		t.Fatal(err)
	}
	if len(b.Files) != 1 {
		t.Fatalf("files = %+v", b.Files)
	}
	var text strings.Builder
	for _, p := range b.Files[0].Parts {
		text.WriteString(p.Text)
	}
	if !slices.Contains(strings.Split(text.String(), "\n"), "AllowUsers admin backup") {
		t.Errorf("no line AllowUsers admin backup in:\n%s", text.String())
	}
}

// TestAllowUsersValues checks which lists #SSHD accepts. Render checks none of
// them: an empty one would let any user log in, and a space or a line break in
// a name would add users or settings to the file.
func TestAllowUsersValues(t *testing.T) {
	def := moduletest.Definition(t, ".", "#SSHD")
	for _, tc := range []struct {
		users    []string
		accepted bool
	}{
		{[]string{"admin", "backup"}, true},
		{[]string{}, false},
		{[]string{"a b"}, false},
		{[]string{"a\nPermitRootLogin yes"}, false},
		{[]string{"a\n"}, false},
		{[]string{"admin", "a b"}, false},
	} {
		err := def.FillPath(cue.ParsePath("allowUsers"), tc.users).Validate(cue.Concrete(true))
		if (err == nil) != tc.accepted {
			t.Errorf("allowUsers %q: err = %v, want accepted %v", tc.users, err, tc.accepted)
		}
	}
}
