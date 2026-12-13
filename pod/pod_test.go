package pod

import (
	"strings"
	"testing"
)

func TestRender(t *testing.T) {
	p := &Pod{
		Name:     "web",
		TimeZone: "America/Toronto",
		Network:  "host",
		Unit:     []Line{{Key: "Requires", Value: "web-secrets.service"}},
		Keys:     []Line{{Key: "PublishPort", Value: "8080:8080"}},
	}
	p.Add(&Container{
		Name:     "web-secrets",
		Detached: true,
		Image:    "example.com/fetch:1",
		Oneshot:  true,
		Unit:     []Line{{Key: "PartOf", Value: "web-pod.service"}},
		Service:  []Line{{Key: "TimeoutStartSec", Value: "5min"}},
	})
	p.Volume("data")
	p.Add(&Container{
		Name:        "web-app",
		Image:       "example.com/app:1",
		AutoUpdate:  "registry",
		Environment: []string{QuoteEnv("GREETING=hello world")},
		Health:      &Health{Cmd: "true", Retries: 3},
		Volume:      []string{"web-data.volume:/data:z"},
		RestartSec:  "5s",
	})

	got, err := p.Render()
	if err != nil {
		t.Fatal(err)
	}
	want := []Quadlet{{
		File: "web.pod",
		Text: `[Unit]
Requires=web-secrets.service

[Pod]
Network=host
PodName=web
PublishPort=8080:8080

[Install]
WantedBy=default.target
`,
	}, {
		File:      "web-secrets.container",
		Container: "web-secrets.service",
		Text: `[Unit]
PartOf=web-pod.service

[Container]
Image=example.com/fetch:1
ContainerName=web-secrets
Environment=TZ=America/Toronto

[Service]
Type=oneshot
RemainAfterExit=yes
TimeoutStartSec=5min
`,
	}, {
		File: "web-data.volume",
		Text: `[Volume]
VolumeName=web-data

[Install]
WantedBy=default.target
`,
	}, {
		File:      "web-app.container",
		Container: "web-app.service",
		Text: `[Container]
Image=example.com/app:1
AutoUpdate=registry
ContainerName=web-app
Environment=TZ=America/Toronto
Environment="GREETING=hello world"
HealthCmd=true
HealthRetries=3
Pod=web.pod
Pull=newer
Volume=web-data.volume:/data:z

[Service]
Restart=always
RestartSec=5s

[Install]
WantedBy=default.target
`,
	}}
	if len(got) != len(want) {
		t.Fatalf("got %d quadlets, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("quadlet %d:\ngot  %+v\nwant %+v", i, got[i], want[i])
		}
	}
	if c := p.Container("web-app"); c == nil || c.Image != "example.com/app:1" {
		t.Errorf("Container(web-app) = %+v", c)
	}
	if c := p.Container("web-data"); c != nil {
		t.Errorf("Container(web-data) = %+v, want nil", c)
	}
}

func TestQuadlet(t *testing.T) {
	p := &Pod{Name: "svc"}
	p.Add(&Container{Name: "svc-app", Image: "x.io/a", Quadlet: map[string][]Line{
		"Container": {{"ShmSize", "1g"}, {"Label", "a=1"}, {"Label", "b=2"}},
		"Unit":      {{"After", "network-online.target"}},
	}})
	q, err := p.Render()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ShmSize=1g\n", "Label=a=1\nLabel=b=2\n", "After=network-online.target\n"} {
		if !strings.Contains(q[1].Text, want) {
			t.Errorf("container lacks %q:\n%s", want, q[1].Text)
		}
	}
}

func TestQuadletRefused(t *testing.T) {
	for _, tc := range []struct {
		name    string
		quadlet map[string][]Line
		want    string
	}{
		{"a key hl sets", map[string][]Line{"Container": {{"Image", "x.io/b"}}}, "quadlet.Container.Image is a key hl sets"},
		{"a key podman doesn't support", map[string][]Line{"Container": {{"Bogus", "1"}}}, "unsupported key 'Bogus' in group 'Container' in svc-app.container"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &Pod{Name: "svc"}
			p.Add(&Container{Name: "svc-app", Image: "x.io/a", Quadlet: tc.quadlet})
			if _, err := p.Render(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestQuoteEnv(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"A=b", "A=b"},
		{"A=b c", `"A=b c"`},
		{"A=b\tc", "\"A=b\tc\""},
		{`A={"b":1}`, `"A={\"b\":1}"`},
		{"A=Phil's", `"A=Phil's"`},
		{`A=C:\dir`, `"A=C:\\dir"`},
	} {
		if got := QuoteEnv(tc.in); got != tc.want {
			t.Errorf("QuoteEnv(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
