package lab

import "github.com/pdeslaur/hl/schema"

hosts: srv01: {
	platform: schema.#Ubuntu & {arch: "amd64"}
	link: "enp1s0"
	ssh: host: "srv01.example.com"
}
