package apparmor

// #Extension extends a service with its apparmor field.
#Extension: {
	// Rules added to a host AppArmor profile through /etc/apparmor.d/local/,
	// reloaded with apparmor_parser when they change, such as a profile the
	// host ships for the app's binary, which confines it in its container
	// too. Needs a host enforcing AppArmor.
	apparmor?: {
		profile: =~"^[a-z0-9_][a-z0-9_.-]*$"
		local:   string
	}
}
