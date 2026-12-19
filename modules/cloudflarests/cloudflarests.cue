package cloudflarests

// #Extension extends a service with its cloudflareSTS field.
#Extension: {
	// cloudflare-sts, which https, a tunnel with an id and extensions act
	// through with the service's JWT-SVIDs, for the broker's profiles named
	// <spiffeID>:acme, <spiffeID>:tunnel or an extension's own, such as
	// <spiffeID>:email, the service's SPIFFE ID from the lab's identity.
	cloudflareSTS?: #CloudflareSTS
}

#CloudflareSTS: {
	url: =~"^https://"
}
