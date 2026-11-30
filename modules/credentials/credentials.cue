package credentials

// #Extension extends a service with its credentials field.
#Extension: {
	// Secrets sealed to the host's TPM, by name: made by hand, once, with
	// `systemd-creds encrypt --with-key=tpm2 --tpm2-pcrs= --name=<name> -
	// /etc/credstore.encrypted/<service>-<name>.cred`. At boot, before the
	// pod starts, each is decrypted into memory and mounted read-only at
	// path in container, readable by its user alone; the pod doesn't start
	// without it. Nothing about it is backed up: keep a recovery copy
	// elsewhere. Needs a macvlan network.
	credentials?: [=~"^[a-z0-9-]+$"]: {
		container: string
		path:      =~"^/"
	}
}
