// Package schema defines what hl understands: hosts, the platforms they run
// on, and the values modules share. Each module defines its own options next
// to its Go code under modules/.
package schema

// #Platform is what the agent needs to know about a host.
#Platform: {
	arch:     "arm" | "arm64" // GOARCH of the agent; arm is armv7
	stateDir: =~"^/"          // agent binary, lock and manifest
	init:     "initd" | "systemd"
	// Run the agent through sudo, for hosts reached as a regular user.
	sudo: *false | bool
}

// #JetKVM keeps the agent in /userdata: firmware updates replace the rest.
#JetKVM: #Platform & {arch: "arm", stateDir: "/userdata/hl", init: "initd"}

#RaspberryPi: #Platform & {arch: "arm64", stateDir: "/var/lib/hl", init: "systemd", sudo: true}

#Host: {
	platform: #Platform
	ssh: {
		host: string
		// Defaults to User in ~/.ssh/config, then the local user.
		user?: string
	}
	// Certificate the host obtains through dns01proxy for its own UI.
	// dns01proxy gets one account per host.
	cert: domains: [...string]
	services: *[] | [...string]
	// Services run under systemd.
	if platform.init == "initd" {services: []}

	// Module instances, by name. The instance's `module` field names the Go
	// module that renders it.
	modules: [string]: #Module
}

#Module: {
	module: string
	...
}

// #Secret is a 1Password secret, relative to op://Personal/HomeInfra/.
#Secret: {op: string}

// #Artifact is a file downloaded when hl runs and checked against sha256.
#Artifact: {
	url:    string
	sha256: =~"^[0-9a-f]{64}$"
	// Path of the file inside a .tar.gz.
	extract?: string
}
