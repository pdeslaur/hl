package nfs

// #NFS mounts shares of an NFS server at boot. systemd creates missing mount
// points. A timer remounts, every 2 minutes, any share whose handle went
// stale, as when the server recreated its export.
#NFS: {
	module: "storage.nfs"
	server: string
	// Mount options of every share without options of its own.
	options: *"soft,timeo=30,_netdev" | string
	// A directory of a read-only root, such as MicroOS's /mnt, every mount
	// point is under: a tmpfs mounted on it first lets systemd create them.
	tmpfs?: =~"^(/[a-z0-9_]+)+$"
	// Shares by mount point. The unit is named after it, so it may only hold
	// characters systemd doesn't escape.
	mounts: [=~"^(/[a-z0-9_]+)+$"]: {
		description: string
		// Exported path on the server.
		export: =~"^/"
		// Mount options replacing the module's, such as "hard" for a share
		// whose writer should wait out the server rather than fail.
		options?: string
	}
}
