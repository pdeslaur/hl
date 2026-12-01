package lab

import (
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/modules/time/chrony"
	"github.com/pdeslaur/hl/modules/ssh/sshd"
)

hosts: [string]: modules: {
	time: chrony.#Chrony & {servers: ["time.cloudflare.com", "nts.netnod.se"]}
	ssh: sshd.#SSHD
}

// A host without a TPM: its agent attests with a key and certificate on disk.
hosts: srv01: {
	platform: schema.#Ubuntu & {arch: "amd64"}
	link: "enp1s0"
	ssh: host:        "srv01.example.com"
	identity: attest: "x509pop"
}

hosts: srv02: {
	platform: schema.#MicroOS & {arch: "arm64"}
	ssh: host: "srv02.example.com"
	link: "enp1s0"
}

// The identity host runs the SPIRE server alone.
hosts: srv03: {
	platform: schema.#MicroOS & {arch: "amd64"}
	ssh: host: "srv03.example.com"
	link: "enp1s0"
}
