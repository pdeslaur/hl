package sshd

// #SSHD has the host's SSH server take keys alone: no password, no
// keyboard-interactive login, and no root login.
#SSHD: {
	module: "ssh.sshd"
}
