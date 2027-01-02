package sshd

// #SSHD has the host's SSH server take keys alone: no password, no
// keyboard-interactive login, and no root login. Removing it restarts the
// server with the distribution's settings, which may allow passwords.
#SSHD: {
	module: "ssh.sshd"
	// Offer the ssh-mldsa44-ed25519 host key, ahead of the others, whatever
	// the distribution's crypto policy lists. Needs OpenSSH 10.6 or later,
	// which won't start with an algorithm it doesn't know.
	mldsaHostKey: *false | bool
	// The only users who may log in, when set. A wrong list locks everyone
	// out: check it with sshd -t -o "AllowUsers=..." on the host first.
	allowUsers?: [...=~"^[a-z_][a-z0-9_-]*$"] & [_, ...]
}
