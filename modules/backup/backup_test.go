package backup

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

// fake records what it is asked to back up.
type fake struct {
	Volumes, Excluded []string
}

func (f *fake) Back(_ modules.Service, volumes, excluded []string, _ *modules.Builder) error {
	f.Volumes, f.Excluded = volumes, excluded
	return nil
}

func init() {
	modules.Register("backup.fake", func() any { return new(fake) })
}

func finish(t *testing.T, b *Backup, volumes ...string) error {
	t.Helper()
	p := &pod.Pod{Name: "svc"}
	for _, v := range volumes {
		p.Volume(v)
	}
	mb := modules.NewBuilder(&bundle.Bundle{}, "svc", map[string]string{})
	if err := b.Finish(modules.Service{Name: "svc"}, p, mb); err != nil {
		return err
	}
	return mb.Err()
}

// TestFinish checks that the implementation backs up every volume of the
// pod but the excluded ones, which it is told of.
func TestFinish(t *testing.T) {
	var b Backup
	if err := json.Unmarshal([]byte(`{"exclude": ["cache"], "fake": {}}`), &b); err != nil {
		t.Fatal(err)
	}
	if err := finish(t, &b, "data", "cache", "caddy"); err != nil {
		t.Fatal(err)
	}
	f := b.Impl.(*fake)
	if !slices.Equal(f.Volumes, []string{"data", "caddy"}) || !slices.Equal(f.Excluded, []string{"cache"}) {
		t.Errorf("backed up %v, excluded %v", f.Volumes, f.Excluded)
	}
}

// TestFinishRefusesUnknownExclude checks that an excluded volume must be one
// of the pod's.
func TestFinishRefusesUnknownExclude(t *testing.T) {
	b := &Backup{Exclude: []string{"cache"}, Impl: &fake{}}
	if err := finish(t, b, "data"); err == nil || !strings.Contains(err.Error(), `backup.exclude names "cache"`) {
		t.Errorf("err = %v, want the unknown volume named", err)
	}
}

// TestDeclined checks backup: false: decoded as declined, rendering nothing,
// asking for nothing, and leaving every volume unbacked.
func TestDeclined(t *testing.T) {
	var b Backup
	if err := json.Unmarshal([]byte("false"), &b); err != nil {
		t.Fatal(err)
	}
	if !b.Declined {
		t.Fatalf("backup: false decoded as %+v", b)
	}
	if err := finish(t, &b, "data"); err != nil {
		t.Fatal(err)
	}
	if len(modules.NeedsOf([]modules.Facet{&b}).Modules) != 0 {
		t.Error("declined backup asks for host modules")
	}
	if got := b.Unbacked([]string{"data"}); len(got) != 1 {
		t.Errorf("unbacked = %v, want data", got)
	}
}

// TestDecodeNeedsOneImplementation checks that a backup names exactly one
// implementation, and rejects unknown fields of its own.
func TestDecodeNeedsOneImplementation(t *testing.T) {
	for data, want := range map[string]string{
		`{"exclude": []}`:            "names none of its implementations",
		`{"fake": {}, "exclud": []}`: "exclud",
		`{"fake": {"volumes": 1}}`:   "fake:",
	} {
		var b Backup
		if err := json.Unmarshal([]byte(data), &b); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", data, err, want)
		}
	}
}
