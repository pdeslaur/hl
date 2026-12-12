package lab

// A notes app's MCP server, for AI agents on laptops: they sign in with the
// issuer themselves, as its agent client, and send an access token for the
// server, which Caddy checks. The server trusts who signed in from a header.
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
	containers: app: image: "ghcr.io/example/notes-mcp:latest"
}
