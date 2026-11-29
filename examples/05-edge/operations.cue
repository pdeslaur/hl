@extern(embed)

package lab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/modules/journal"
)

// Every Pi's journal goes to VictoriaLogs, each uploader authenticated with an
// SVID of its own.
for name in ["pi01", "pi02", "pi03"] {
	hosts: (name): modules: "journal": journal.#Upload & {
		url: "https://victorialogs.home.arpa:9443/insert/journald"
		if hosts[name].platform.packages == "transactional" {selinux: true}
	}
}

services: victorialogs: {
	host:    "pi01"
	uid:     2006
	network: "apps"
	mtls: {
		port:   9443
		target: 9428
		// GAP(05.6): a host's unit as a caller by host and unit, rather than
		// its SPIFFE ID spelled out.
		callers: {for h in ["pi01", "pi02", "pi03"] {
			(h): {
				host: {name: h, unit: "journal-upload"}
				requests: [{method: "POST", path: "/insert/journald"}]
			}
		}}
	}
	noBackup: ["data"]
	containers: app: {
		image: "docker.io/victoriametrics/victoria-logs:v1"
		exec:  "-httpListenAddr=127.0.0.1:9428 -retentionPeriod=30d"
		volumes: "/victoria-logs-data": "data"
	}
}

// GAP(05.4): only images an approver signed are installed. The approver mirrors
// each image's newest version matching its tag (":10" is the newest 10.x.x)
// into the mirror and signs it; hl renders quadlets naming the mirror, and
// each host's policy.json rejects anything the key didn't sign.
images: hl.#Approval & {
	mirror:    "us-docker.pkg.dev/lab-images/approved"
	publicKey: _ @embed(file=approver.pub, type=text)
	// Accepted unsigned for a while, so a broken approver doesn't block an
	// urgent change.
	unsigned: ["docker.io/victoriametrics/victoria-logs:v1"]
}

// GAP(05.5): hlet, the dashboard's narrow path to each host. Every service
// may be restarted from the dashboard by default.
hlet: hl.#Hlet & {
	dashboard: "dashboard"
	// The identity host gets hlet read-only: a snapshot, no actions.
	readOnly: ["pi03"]
}

services: dashboard: {
	host:    "pi02"
	uid:     2007
	network: "apps"
	https: {
		port: 8080
		domains: ["dash.example.com"]
		auth: {
			clientID:        "00000000-0000-4000-8000-000000000007"
			clientAssertion: "spiffe"
		}
	}
	// GAP(05.5): the dashboard's image is hl's; it compiles the spec into its
	// bundle and calls hlet on each host over mTLS.
}

services: pocketid: hlet: actions: ["restart"] // stopped, it takes the dashboard's login with it
services: jellyfin: hlet: actions: ["restart", "stop"]
services: "spire-server": hlet: actions: []
