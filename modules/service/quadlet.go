package service

import "strings"

// kv is one line of a unit file section. Repeated keys are repeated kvs.
type kv struct{ key, value string }

// unit is a systemd or quadlet unit file: an optional [Unit] section, the
// main section, an optional [Service] section and an [Install] section.
type unit struct {
	unit     []kv
	section  string // e.g. "Container"
	main     []kv
	service  []kv
	wantedBy string // "" for no [Install] section
}

// String renders the unit as podman-systemd.unit(5) expects.
func (u unit) String() string {
	var lines []string
	if len(u.unit) > 0 {
		lines = append(lines, "[Unit]")
		lines = append(lines, render(u.unit, false)...)
		lines = append(lines, "")
	}
	lines = append(lines, "["+u.section+"]")
	lines = append(lines, render(u.main, true)...)
	if len(u.service) > 0 {
		lines = append(lines, "", "[Service]")
		lines = append(lines, render(u.service, false)...)
	}
	if u.wantedBy != "" {
		lines = append(lines, "", "[Install]", "WantedBy="+u.wantedBy)
	}
	return strings.Join(lines, "\n") + "\n"
}

func render(kvs []kv, quote bool) []string {
	out := make([]string, 0, len(kvs))
	for _, l := range kvs {
		v := l.value
		if quote {
			v = quoteValue(v)
		}
		out = append(out, l.key+"="+v)
	}
	return out
}

// quoteValue quotes KEY=VALUE entries whose value contains a space, as in
// Environment="A=b c". Command lines such as Exec= aren't KEY=VALUE, so their
// spaces separate arguments and stay unquoted.
func quoteValue(v string) string {
	if strings.Contains(v, "=") && strings.Contains(v, " ") &&
		!(strings.HasPrefix(v, `"`) && strings.HasSuffix(v, `"`)) {
		return `"` + v + `"`
	}
	return v
}

// lines builds kvs, skipping empty values.
type lines []kv

func (l *lines) add(key string, values ...string) {
	for _, v := range values {
		if v != "" {
			*l = append(*l, kv{key, v})
		}
	}
}
