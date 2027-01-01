package backup

// #Backup is what every backup shares: it holds the service's ~/.config and
// its named volumes, sidecars' included, but the excluded ones. A service's
// backup field is false, acknowledging that it keeps no backups, or #Backup
// with one key naming what backs it up, such as restic. Without it, hl check,
// hl plan and hl apply warn of the service's named volumes, and hl move
// refuses to leave them behind without --discard-data.
#Backup: {
	// Named volumes the backup leaves out, such as downloads in progress.
	exclude: *[] | [...=~"^[a-z0-9-]+$"]
}
