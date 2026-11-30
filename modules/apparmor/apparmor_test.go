package apparmor

import (
	"strings"
	"testing"

	"github.com/pdeslaur/hl/internal/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

func extend(lsm bundle.LSM) (*bundle.Bundle, error) {
	bb := &bundle.Bundle{}
	b := modules.NewBuilder(bb, "svc", map[string]string{})
	s := modules.Service{Name: "svc", Pod: "svc-pod.service", Host: modules.Host{Name: "h", Platform: bundle.Platform{LSM: lsm}}}
	return bb, (&AppArmor{Profile: "transmission", Local: "/config/ rw,\n"}).Extend(s, &pod.Pod{Name: "svc"}, b)
}

func TestExtend(t *testing.T) {
	bb, err := extend(bundle.AppArmor)
	if err != nil {
		t.Fatal(err)
	}
	if len(bb.Files) != 1 {
		t.Fatalf("files = %+v", bb.Files)
	}
	f := bb.Files[0]
	if f.Path != "/etc/apparmor.d/local/transmission" || f.Unit != "svc-pod.service" || strings.Join(f.Trigger, " ") != "apparmor_parser -r /etc/apparmor.d/transmission" {
		t.Errorf("file = %+v", f)
	}
}

func TestExtendRefusesOtherLSMs(t *testing.T) {
	if _, err := extend(bundle.SELinux); err == nil || !strings.Contains(err.Error(), `h enforces "selinux"`) {
		t.Errorf("err = %v", err)
	}
}
