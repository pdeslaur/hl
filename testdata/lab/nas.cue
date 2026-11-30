package lab

// The NAS whose shares hold the services' backups and media. A host mounts
// those its services use.
nas: {
	server: "nas.example.com"
	shares: {
		backups: export: "/export/backups"
		// Its writer waits out the NAS instead of failing.
		media: {export: "/export/media", options: "hard,_netdev"}
	}
}
