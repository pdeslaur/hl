package nfs

// #NAS is the lab's NFS server and the shares it exports, by name. A host
// mounts each share its services use at /mnt/nas/<share>, with the NAS's
// mount options: the share's own, else the host's (#Host.nas), else the NAS's.
#NAS: {
	server: string
	// Mount options of every share without options of its own. hl always adds
	// nosuid and nodev to a share's options, wherever they're set, and refuses
	// suid and dev.
	options: *"soft,timeo=30,_netdev,nosuid,nodev" | string
	// Shares by name, which names their mount point and its unit.
	shares: [=~"^[a-z0-9_]+$"]: {
		// Exported path on the server.
		export: =~"^/"
		// Mount options replacing the NAS's, such as "hard,_netdev" for a
		// share whose writer should wait out the server rather than fail.
		options?: string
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
