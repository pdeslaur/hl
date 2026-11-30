package edge

// #Edge is what every edge shares: a host outside the home, such as
// Cloudflare's network or a cloud instance, passes the internet's traffic in
// to the service, which needs nothing open at home. A service's edge field
// adds one key naming the edge, such as cloudflared or wireguard, which
// refuses what it can't carry.
#Edge: {
	// The public hostnames the edge serves over HTTP: https.domains by
	// default, with https.
	domains?: [string, ...string]
	// TCP ports the edge passes through as they are, viewers' addresses
	// intact.
	ports?: [int & >0 & <65536, ...int & >0 & <65536]
}
