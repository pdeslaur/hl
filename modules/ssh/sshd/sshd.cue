package sshd

// #SSHD has the host's SSH server take keys alone: no password, no
// keyboard-interactive login, and no root login.
#SSHD: {
	module: "ssh.sshd"
	// Offer the ssh-mldsa44-ed25519 host key, ahead of the others, whatever
	// the distribution's crypto policy lists. Needs OpenSSH 10.6 or later,
	// which won't start with an algorithm it doesn't know.
	mldsaHostKey: *false | bool
}
