package lab

import (
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/modules/time/chrony"
	"github.com/pdeslaur/hl/modules/ssh/sshd"
)

// Every host but the JetKVM, which has no systemd to run them.
hosts: [!="kvm"]: modules: {
	time: chrony.#Chrony & {servers: ["time.cloudflare.com", "nts.netnod.se"]}
	ssh: sshd.#SSHD
}

// With a TPM add-on board: its agent attests with a DevID.
hosts: pi: {
	platform: schema.#Debian & {arch: "arm64", netconfig: "networkmanager"}
	link: "eth0"
	ssh: host: "pi.example.com"
}

// A host without a TPM: its agent attests with a key and certificate on disk.
hosts: srv01: {
	platform: schema.#Ubuntu & {arch: "amd64"}
	link: "enp1s0"
	ssh: host:        "srv01.example.com"
	identity: attest: "x509pop"
}

// The identity host runs the SPIRE server alone.
hosts: srv02: {
	platform: schema.#MicroOS & {arch: "amd64"}
	link: "enp1s0"
	ssh: host: "srv02.example.com"
	// Its shares' mount points under MicroOS's read-only /mnt.
	nas: tmpfs: "/mnt"
}
