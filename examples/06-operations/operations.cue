@extern(embed)

package lab

import "github.com/pdeslaur/hl/modules/logs/journal"

// Every server's journal goes to VictoriaLogs, each uploader authenticated with an
// SVID of its own, limited to one path.
for name in ["pi", "srv01", "srv02"] {
	hosts: (name): modules: "journal": journal.#Upload & {
		url: "https://victorialogs.example.com:9443/insert/journald"
	}
}

services: victorialogs: {
	host:    "srv01"
	uid:     2006
	network: "apps"
	// Its UI, and the proxy limiting what the uploaders may send.
	https: {
		port: 9428
		domains: ["logs.example.com"]
	}
	mtls: {
		target: 9428
		// Each host's journal-upload unit; hl registers its identity.
		callers: {for h in ["pi", "srv01", "srv02"] {
			(h): {
				host: {name: h, unit: "journal-upload"}
				// Allowed the same request, so they share one listener.
				port: 9443
				requests: [{method: "POST", path: "/insert/journald"}]
			}
		}}
	}
	backup: exclude: ["data"]
	containers: app: {
		image: "docker.io/victoriametrics/victoria-logs:v1"
		exec:  "-httpListenAddr=127.0.0.1:9428 -retentionPeriod=30d"
		volumes: "/victoria-logs-data": "data"
	}
}

// Only images the approver signed are installed. The approver mirrors each
// image's newest version matching its tag (":10" is the newest 10.x.x) and
// signs it; hl renders quadlets naming the mirror, and each host's policy.json
// rejects anything the key didn't sign.
images: {
	mirror:    "us-docker.pkg.dev/lab-images/approved"
	publicKey: _ @embed(file=approver.pub, type=text)
	// Accepted unsigned for a while, so a broken approver doesn't block an
	// urgent change.
	unsigned: ["docker.io/victoriametrics/victoria-logs:v1"]
}

// A dashboard with a card per service, and hlet on each host acting for it.
// Every service may be restarted from it unless it says otherwise.
hlet: {
	dashboard: "dashboard"
	// Who may: the members of PocketID's admins group.
	adminClaims: groups: "admins"
	// The identity host gets hlet read-only: a snapshot, no actions.
	readOnly: ["srv02"]
}

// hl fills in its containers.
services: dashboard: {
	host:    "srv01"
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
}

services: pocketid: hlet: actions: ["restart"] // stopped, it takes the dashboard's login with it
services: jellyfin: hlet: actions: ["restart", "stop"]
services: "spire-server": hlet: actions: []
