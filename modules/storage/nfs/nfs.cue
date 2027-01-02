package nfs

// #NAS is the lab's NFS server and the shares it exports, by name. A host
// mounts each share its services use at /mnt/nas/<share>, with the NAS's
// mount options: the share's own, else the host's (#Host.nas), else the NAS's.
#NAS: {
	// A hostname, an IPv4 address or a bracketed IPv6 address. systemd expands
	// % in it, so a zone such as %br0 is written %%br0.
	server: =~"^([A-Za-z0-9_][A-Za-z0-9._-]*|\\[[0-9A-Fa-f:.]+(%{1,2}[A-Za-z0-9_.-]+)?\\])$"
	// Mount options of every share without options of its own, without
	// whitespace or control characters. hl always adds nosuid and nodev to a
	// share's options, wherever they're set, and refuses suid and dev.
	options: *"soft,timeo=30,_netdev,nosuid,nodev" | =~"^[^\\pZ\\p{Cc}]*$"
	// Shares by name, which names their mount point and its unit.
	shares: [=~"^[a-z0-9_]+$"]: {
		// Exported path on the server, without control characters or a
		// trailing \, which would join the unit's next line to it. Spaces are
		// fine.
		export: =~"^/(\\P{Cc}*[^\\\\\\p{Cc}])?$"
		// Mount options replacing the NAS's, such as "hard,_netdev" for a
		// share whose writer should wait out the server rather than fail.
		options?: =~"^[^\\pZ\\p{Cc}]*$"
	}
}

// #NFSPath is a directory of one of the lab's NAS shares: the share itself,
// or path inside it, without a leading or trailing /, . or .. segments, or
// control characters such as line breaks. Spaces and quotes are fine.
#NFSPath: {
	share: =~"^[a-z0-9_]+$"
	path?: =~"^[^/\\p{Cc}]\\P{Cc}*$" & !~"(^|/)\\.\\.?(/|$)" & !~"/$"
}

// #NFSVolume is a directory of a share mounted into a container, read-only
// with ro.
#NFSVolume: {
	#NFSPath
	ro?: bool
}
