package apparmor

import (
	"fmt"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

func extend(lsm bundle.LSM, profile string) (*bundle.Bundle, error) {
	bb := &bundle.Bundle{}
	b := modules.NewBuilder(bb, "svc", map[string]string{})
	s := modules.Service{Name: "svc", Pod: "svc-pod.service", Host: modules.Host{Name: "h", Platform: bundle.Platform{LSM: lsm}}}
	return bb, (&AppArmor{Profile: profile, Local: "/config/ rw,\n"}).Extend(s, &pod.Pod{Name: "svc"}, b)
}

func TestExtend(t *testing.T) {
	for _, profile := range []string{"transmission", "usr.sbin.dnsmasq"} {
		t.Run(profile, func(t *testing.T) {
			bb, err := extend(bundle.AppArmor, profile)
			if err != nil {
				t.Fatal(err)
			}
			if len(bb.Files) != 1 {
				t.Fatalf("files = %+v", bb.Files)
			}
			f := bb.Files[0]
			if f.Path != "/etc/apparmor.d/local/"+profile || f.Unit != "svc-pod.service" || strings.Join(f.Trigger, " ") != "apparmor_parser -r /etc/apparmor.d/"+profile {
				t.Errorf("file = %+v", f)
			}
		})
	}
}

func TestExtendRefusesProfileNames(t *testing.T) {
	for _, profile := range []string{"", ".", "..", ".x", "-x", "a/b", "../x", "x\n"} {
		t.Run(profile, func(t *testing.T) {
			bb, err := extend(bundle.AppArmor, profile)
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("apparmor.profile %q", profile)) {
				t.Errorf("err = %v", err)
			}
			if len(bb.Files) != 0 {
				t.Errorf("files = %+v", bb.Files)
			}
		})
	}
}

func TestExtendRefusesOtherLSMs(t *testing.T) {
	if _, err := extend(bundle.SELinux, "transmission"); err == nil || !strings.Contains(err.Error(), `h enforces "selinux"`) {
		t.Errorf("err = %v", err)
	}
}
