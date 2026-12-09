package udev

// #Udev opens the host's GPU render nodes, /dev/dri/renderD*, to every user,
// as systemd does upstream, so a service's rootless container given one as a
// device can use it: the container's users are subordinate ids, in none of
// the host's groups. A render node offers rendering, compute and video
// encoding, not the display, whose card nodes keep their mode.
#Udev: {
	module: "gpu.udev"
}
