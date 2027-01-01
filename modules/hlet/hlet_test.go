package hlet

import (
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

// extend returns the text of the files that radarr's actions add, by path.
func extend(t *testing.T, actions ...string) map[string]string {
	t.Helper()
	b := &bundle.Bundle{}
	s := modules.Service{Name: "radarr", Host: modules.Host{Platform: bundle.Platform{Init: bundle.Systemd, StateDir: "/var/lib/hl"}}}
	if err := (&HLet{Actions: actions}).Extend(s, nil, modules.NewBuilder(b, "radarr", map[string]string{})); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range b.Files {
		if f.Owner != modules.RootOwner || f.Mode != 0o644 {
			t.Errorf("%s is %s's, mode %s", f.Path, f.Owner, f.Mode)
		}
		if strings.HasSuffix(f.Path, ".service") && f.Reloads == nil {
			t.Errorf("%s doesn't reload systemd", f.Path)
		}
		files[f.Path] = f.Parts[0].Text
	}
	// The agent would start a declared unit on every apply.
	if len(b.Units) != 0 {
		t.Errorf("units = %v, want none", b.Units)
	}
	return files
}

func TestActions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		actions []string
		want    []string
	}{
		{"restart", []string{"restart"}, []string{"restart"}},
		{"restart and stop", []string{"restart", "stop"}, []string{"restart", "stop"}},
		{"repeated", []string{"stop", "restart", "stop"}, []string{"restart", "stop"}},
		{"none", []string{}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := extend(t, tc.actions...)
			if len(files) != 2*len(tc.want) {
				t.Errorf("%d files, want a unit and a rule for each of %v", len(files), tc.want)
			}
			for _, action := range []string{"restart", "stop"} {
				unit, hasUnit := files["/etc/systemd/system/hl-"+action+"@radarr.service"]
				rule, hasRule := files["/etc/polkit-1/rules.d/50-hl-"+action+"@radarr.rules"]
				if want := slices.Contains(tc.want, action); hasUnit != want || hasRule != want {
					t.Errorf("%s: unit %t, rule %t, want %t", action, hasUnit, hasRule, want)
				}
				if !hasUnit {
					continue
				}
				if want := "\nExecStart=/var/lib/hl/bin/hl-agent " + action + " --state /var/lib/hl --scope radarr\n"; !strings.Contains(unit, want) {
					t.Errorf("unit = %s, want %q", unit, want)
				}
				// A failed wait, unlike a failed restart, is ignored.
				wait := "\nExecStartPost=-/var/lib/hl/bin/hl-agent wait --state /var/lib/hl --scope radarr\n"
				if got, want := strings.Contains(unit, wait), action == "restart"; got != want {
					t.Errorf("%s waits for the containers: %t, want %t", action, got, want)
				}
				if want := `action.lookup("unit") == "hl-` + action + `@radarr.service"`; !strings.Contains(rule, want) {
					t.Errorf("rule = %s, want %s", rule, want)
				}
			}
		})
	}
}

func TestRule(t *testing.T) {
	const want = `// Lets hlet start this unit, and do nothing else to it.
polkit.addRule(function(action, subject) {
	if (action.id == "org.freedesktop.systemd1.manage-units" &&
		subject.user == "hlet" &&
		action.lookup("verb") == "start" &&
		action.lookup("unit") == "hl-restart@radarr.service") {
		return polkit.Result.YES;
	}
});
`
	if got := extend(t, "restart")["/etc/polkit-1/rules.d/50-hl-restart@radarr.rules"]; got != want {
		t.Errorf("rule = %s, want %s", got, want)
	}
}

func TestAdminsEnv(t *testing.T) {
	a := &Admins{Issuer: "https://id.example.com", ClientID: "dash", Claims: map[string]string{"https://example.com/roles": "ops", "groups": `100% "lab" admins`}}
	want := []string{
		"Environment=HLET_ISSUER=https://id.example.com",
		"Environment=HLET_CLIENT_ID=dash",
		`Environment="HLET_ADMIN_CLAIMS={\"groups\":\"100%% \\\"lab\\\" admins\",\"https://example.com/roles\":\"ops\"}"`,
	}
	if got, err := a.env(); err != nil || !slices.Equal(got, want) {
		t.Errorf("env = %q, %v, want %q", got, err, want)
	}
	if got, err := (*Admins)(nil).env(); err != nil || got != nil {
		t.Errorf("env without admins = %q, %v, want none", got, err)
	}
}
