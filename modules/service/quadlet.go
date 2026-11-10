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
		lines = append(lines, render(u.unit)...)
		lines = append(lines, "")
	}
	lines = append(lines, "["+u.section+"]")
	lines = append(lines, render(u.main)...)
	if len(u.service) > 0 {
		lines = append(lines, "", "[Service]")
		lines = append(lines, render(u.service)...)
	}
	if u.wantedBy != "" {
		lines = append(lines, "", "[Install]", "WantedBy="+u.wantedBy)
	}
	return strings.Join(lines, "\n") + "\n"
}

func render(kvs []kv) []string {
	out := make([]string, 0, len(kvs))
	for _, l := range kvs {
		out = append(out, l.key+"="+l.value)
	}
	return out
}

// quoteEnv quotes an environment entry whose value contains a space, as in
// Environment="A=b c"; unquoted, the space would separate two entries.
func quoteEnv(v string) string {
	if strings.Contains(v, " ") &&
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
