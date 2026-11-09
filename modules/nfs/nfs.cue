package nfs

// #NFS mounts shares of an NFS server at boot. systemd creates missing mount
// points.
#NFS: {
	module: "nfs"
	server: string
	// Mount options of every share.
	options: *"soft,timeo=30,_netdev" | string
	// Shares by mount point. The unit is named after it, so it may only hold
	// characters systemd doesn't escape.
	mounts: [=~"^(/[a-z0-9_]+)+$"]: {
		description: string
		// Exported path on the server.
		export: =~"^/"
	}
}
