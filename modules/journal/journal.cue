package journal

// #Upload sends the host's journal to a server with systemd-journal-upload,
// which authenticates with an X.509-SVID of its own: before each start, the
// unit fetches it from the host's SPIRE agent into a directory only its
// dynamic user reads, and a timer restarts it every 12 hours, well before
// the SVID expires; it resumes from its saved cursor. The SVID is
// spiffe://<trust domain>/host/<host>/<name>, selecting unit, an entry
// spire.#Entries renders from these fields. Needs the spire.agent module.
#Upload: {
	module: "journal.upload"
	// The server's journald endpoint, to which journal-upload appends
	// /upload. The name must be in the server's certificate: journal-upload
	// checks it.
	url: =~"^https://[a-z0-9.-]+(:[0-9]+)?(/[A-Za-z0-9/._-]*)?$"
	// For a host enforcing SELinux, whose policy confines journal-upload
	// to journal-remote's port: a policy module, hl-journal-upload, labels
	// url's port as that port, journal_remote_port_t. url must then name its
	// port, 1024 or above, so no well-known port is relabeled.
	selinux: *false | bool
	// The SVID's name, under the host's, and the unit it selects.
	name: "journal-upload"
	unit: "systemd-journal-upload.service"
}
