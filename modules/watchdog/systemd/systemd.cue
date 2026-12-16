package systemd

// #Watchdog has systemd keep the host's hardware watchdog from expiring, so
// that the hardware resets a host whose kernel or systemd hangs. It doesn't
// notice a host that runs but lost its network. Applying it fails on a host
// without a watchdog device.
#Watchdog: {
	module: "watchdog.systemd"
	// How long systemd may go without answering before the reset.
	timeout: *"1min" | =~"^[1-9][0-9]*(s|min)$"
}
