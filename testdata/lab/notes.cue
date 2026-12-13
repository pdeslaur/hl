package lab

// An MCP server taking access tokens from an agent client.
services: notes: {
	host:    "pi01"
	uid:     2008
	network: "lan"
	backup:  false
	https: {
		port: 8081
		domains: ["notes-mcp.example.com"]
		caddy: acme: dns: cloudflare: token: op: "op://Lab/Secrets/CLOUDFLARE_DNS_TOKEN"
		bearer: {
			resource: "https://notes-mcp.example.com"
			clientIDs: ["00000000-0000-0000-0000-000000000008"]
			forwardClaims: sub: "X-Notes-User"
		}
	}
	// Posts events to the site.
	mtls: calls: site: {}
	containers: app: image: "ghcr.io/example/notes-mcp:latest"
}
