package jetkvm

// #TLS writes a lego deploy hook that installs the certificate as the
// JetKVM's custom TLS certificate, then reboots for jetkvm_app to load it.
// Point lego's deployHook at hook.
#TLS: {
	module: "devices.jetkvm.tls"
	hook:   *"/userdata/lego/install-cert" | =~"^/"
}

// #BlockHTTP rejects jetkvm_app's plain HTTP on port 80 from the network.
#BlockHTTP: {
	module:     "devices.jetkvm.blockHTTP"
	initScript: *"S15block-http" | =~"^S[0-9][0-9][a-z0-9-]+$"
}
