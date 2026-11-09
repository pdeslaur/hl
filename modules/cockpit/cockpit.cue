package cockpit

// #TLS writes a lego deploy hook that installs the certificate for Cockpit's
// web UI. Point lego's deployHook at hook.
#TLS: {
	module: "cockpit.tls"
	hook:   *"/var/lib/lego/install-cert" | =~"^/"
	// Names the certificate in /etc/cockpit/ws-certs.d.
	domain: string
}
