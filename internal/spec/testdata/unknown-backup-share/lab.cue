package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: pi01: {platform: schema.#Ubuntu & {arch: "arm64"}, ssh: host: "pi01.example.com"}

nas: {server: "nas.example.com", shares: backups: export: "/export/backups"}

services: gatus: {
	host: "pi01"
	uid:  2000
	containers: app: image: "x.io/gatus"
	backup: restic: {
		repository: nfs: share: "offsite"
		password: env: "RESTIC_PASSWORD"
	}
}
