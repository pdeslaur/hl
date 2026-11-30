package schema

// #SSO is the lab's single sign-on: the OIDC issuer every service's
// https.auth signs users in with, which is the lab's own service. kind
// names the issuer's software, enabling what it supports beyond OIDC.
#SSO: {
	issuer: =~"^https://"
	// pocketid accepts a client's JWT-SVID as its credential, which
	// https.auth.clientAssertion: "spiffe" uses.
	kind: *"oidc" | "pocketid"
}
