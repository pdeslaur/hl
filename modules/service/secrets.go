package service

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/pod"
)

// PodmanSecret mirrors #PodmanSecret: a secret, parts joining secrets and
// text, or a secret the key broker derives.
type PodmanSecret struct {
	Op     string       `json:"op,omitempty"`
	Env    string       `json:"env,omitempty"`
	Parts  []SecretPart `json:"parts,omitempty"`
	Derive *Derive      `json:"derive,omitempty"`
}

// SecretPart mirrors #SecretPart: text, a secret, possibly hashed, or a
// derived secret.
type SecretPart struct {
	Text   string  `json:"text,omitempty"`
	Op     string  `json:"op,omitempty"`
	Env    string  `json:"env,omitempty"`
	HMAC   string  `json:"hmac,omitempty"`
	Bcrypt bool    `json:"bcrypt,omitempty"`
	Derive *Derive `json:"derive,omitempty"`
}

// secret returns the part's secret, unset for text or a derived secret.
func (p SecretPart) secret() modules.Secret { return modules.Secret{Op: p.Op, Env: p.Env} }

// Derive mirrors #Derive, and is a secret as keybroker fetch takes it.
type Derive struct {
	Name     string `json:"name"`
	Version  int    `json:"version"`
	Bytes    int    `json:"bytes"`
	Encoding string `json:"encoding"`
}

// derived reports whether the key broker derives the secret, or part of it:
// it's then no podman secret, but an env file the fetch unit writes.
func (s PodmanSecret) derived() bool {
	if s.Derive != nil {
		return true
	}
	return slices.ContainsFunc(s.Parts, func(p SecretPart) bool { return p.Derive != nil })
}

// fetchPart is a part of a file keybroker fetch writes: text, or a derived
// secret.
type fetchPart struct {
	Text   string  `json:"text,omitempty"`
	Derive *Derive `json:"derive,omitempty"`
}

// fetchFile is a file keybroker fetch writes: Variable=<its parts>.
type fetchFile struct {
	Name     string      `json:"name"`
	Variable string      `json:"variable"`
	Parts    []fetchPart `json:"parts"`
}

// fetchParts returns a derived secret's parts. Joining one with a 1Password
// field would put the field in the fetch unit's environment, so it can't.
func (s PodmanSecret) fetchParts() ([]fetchPart, error) {
	if s.Derive != nil {
		return []fetchPart{{Derive: s.Derive}}, nil
	}
	var parts []fetchPart
	for _, p := range s.Parts {
		switch {
		case p.Derive != nil:
			parts = append(parts, fetchPart{Derive: p.Derive})
		case p.secret().IsSet():
			return nil, fmt.Errorf("joins a derived secret with the secret %s", p.secret().Bundle().Ref)
		case strings.ContainsAny(p.Text, "\n\r\x00"):
			return nil, fmt.Errorf("text %q spans lines, which an env file can't hold", p.Text)
		default:
			parts = append(parts, fetchPart{Text: p.Text})
		}
	}
	return parts, nil
}

func (s PodmanSecret) parts() ([]bundle.Part, error) {
	if s.Parts == nil {
		return []bundle.Part{{Secret: modules.Secret{Op: s.Op, Env: s.Env}.Bundle()}}, nil
	}
	return bundleParts(s.Parts)
}

func bundleParts(ps []SecretPart) ([]bundle.Part, error) {
	var parts []bundle.Part
	for _, p := range ps {
		switch {
		case p.Derive != nil:
			return nil, fmt.Errorf("derived secret %s: only containers read derived secrets, from env files", p.Derive.Name)
		case !p.secret().IsSet():
			parts = append(parts, bundle.Text(p.Text))
		case p.Bcrypt && p.HMAC == "":
			return nil, fmt.Errorf("secret %s: bcrypt hashes a derived password, but hmac is unset", p.secret().Bundle().Ref)
		default:
			secret := p.secret().HMAC(p.HMAC)
			secret.Bcrypt = p.Bcrypt
			parts = append(parts, bundle.Part{Secret: secret})
		}
	}
	return parts, nil
}

// secretsDir holds the env files of the service's derived secrets, on tmpfs.
func (s *Service) secretsDir() string {
	return fmt.Sprintf("/run/user/%d/secrets", s.UID)
}

// svidFile is where a container setting jwtSVID has its JWT-SVID written, on
// tmpfs.
func (s *Service) svidFile(container string) string {
	return fmt.Sprintf("/run/user/%d/svids/%s.jwt", s.UID, container)
}

// variableRE matches the environment variable names keybroker fetch accepts.
var variableRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// derivedEnvFile returns the env file a container listing a derived secret
// as line reads: <NAME>.env setting NAME, or, with target=TARGET,
// <NAME>-<TARGET>.env setting TARGET. Its parts are left to fill.
// A variable holds no hyphen, so two secrets never share a file, though their
// names may hold some.
func derivedEnvFile(line string) (fetchFile, error) {
	name, opts, _ := strings.Cut(line, ",")
	var typ, target string
	for o := range strings.SplitSeq(opts, ",") {
		k, v, _ := strings.Cut(o, "=")
		switch k {
		case "":
			// A line without options.
		case "type":
			typ = v
		case "target":
			target = v
		default:
			return fetchFile{}, fmt.Errorf("derived secret %s: option %q: only type and target apply", name, o)
		}
	}
	if typ != "env" {
		return fetchFile{}, fmt.Errorf("derived secret %s: list it with type=env, the only type it has", name)
	}
	f := fetchFile{Name: name + ".env", Variable: name}
	if target != "" {
		f = fetchFile{Name: name + "-" + target + ".env", Variable: target}
	}
	if !variableRE.MatchString(f.Variable) {
		return fetchFile{}, fmt.Errorf("derived secret %s: %q isn't a valid variable name: set target to one, of letters, digits and _, not starting with a digit", name, f.Variable)
	}
	return f, nil
}

// renderFetch renders the oneshot unit fetching the service's derived
// secrets into env files before the pod starts, and the settings it reads.
// It runs outside the pod, in the host's network namespace: the key broker
// accepts only the hosts' addresses. The service's user manager runs it, so
// the agent attests it as the service. As the container's root, which is the
// service's uid, it writes files the service's containers read. It's part of
// the pod: restarting the pod fetches them again.
func (s *Service) renderFetch(r *renderer, pd *pod.Pod, files map[string]fetchFile) error {
	wi, ok := workloadidentity.Of(s.Facets)
	if !ok {
		return fmt.Errorf("%s: derived secrets need workloadidentity", s.Name)
	}
	api := wi.WorkloadAPI()
	brokerURL, brokerID := wi.Keybroker()
	list := slices.SortedFunc(maps.Values(files), func(a, b fetchFile) int {
		return strings.Compare(a.Name, b.Name)
	})
	js, err := json.Marshal(list)
	if err != nil {
		return err
	}
	// An env file, which podman reads without unquoting, unlike the JSON in
	// an Environment= line.
	settings := r.p.Config + "/keybroker.env"
	r.file(settings, r.owner, strings.Join([]string{
		api.Env(),
		"BROKER_URL=" + brokerURL,
		"BROKER_ID=" + brokerID,
		"DIR=/secrets",
		"FILES=" + string(js),
	}, "\n")+"\n", r.p.Pod, nil)

	pd.Add(&pod.Container{
		Image: s.Sidecars.Keybroker,
		// Out of the pod, which pulls it in.
		Detached: true,
		// Auto-updating it would restart the pod, which requires it: each
		// start pulls a newer image instead.
		AutoUpdate:      "off",
		Pull:            "newer",
		Name:            s.Name + "-secrets",
		DropCapability:  []string{"ALL"},
		EnvironmentFile: []string{settings},
		Exec:            "fetch",
		Group:           "0",
		Network:         "host",
		NoNewPrivileges: true,
		Oneshot:         true,
		User:            "0",
		Volume: []string{
			api.Volume,
			s.secretsDir() + ":/secrets",
		},
		Unit: []pod.Line{{Key: "PartOf", Value: r.p.Pod}},
		// The bind mount's source must exist. The fetch retries while the broker
		// is unreachable, until the timeout fails the pod's start.
		Service: []pod.Line{{Key: "ExecStartPre", Value: "/usr/bin/mkdir -p -m 0700 " + s.secretsDir()}, {Key: "TimeoutStartSec", Value: "5min"}},
	})
	return nil
}
