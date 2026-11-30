package chrony

// #Chrony sets the host's time with chrony, from servers authenticated with
// NTS, and nothing else: no pool, and no servers from DHCP.
#Chrony: {
	module: "time.chrony"
	// NTS servers, such as time.cloudflare.com.
	servers: [...=~"^[a-z0-9.-]+$"] & [_, ...]
}
