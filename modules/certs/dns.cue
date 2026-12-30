package certs

import "github.com/pdeslaur/hl/schema"

// #ACMEDNS answers ACME DNS-01 challenges through one provider, for a
// service's https proxy and a host's lego alike:
// - cloudflare: Cloudflare's API with a token limited to the zone's DNS;
// - cloudflareSTS: cloudflare-sts, as the broker's <spiffeID>:acme profile
//   allows, with no token stored anywhere: a service's, which implies
//   workloadidentity and needs cloudflareSTS;
// - generic: any other provider the client has, by its name there.
// resolvers are the nameservers the client asks for a challenge's TXT record
// before the CA looks, propagationDelay how long it waits first, and
// propagationTimeout how long it keeps asking: a network whose DNS lags
// behind the zone's needs more time. A resolver is a name or an IP address,
// with an optional port, such as 1.1.1.1:53 or [2606:4700:4700::1111]:53.
#ACMEDNS: {
	{
		cloudflare: {token: schema.#Secret}
		cloudflareSTS?: _|_
		generic?:       _|_
	} | {
		cloudflareSTS: {}
		cloudflare?: _|_
		generic?:    _|_
	} | {
		generic:        #DNSGeneric
		cloudflare?:    _|_
		cloudflareSTS?: _|_
	}
	resolvers?: [#Resolver, ...#Resolver]
	propagationDelay?:   =~"^[0-9]+[smh]$"
	propagationTimeout?: =~"^([0-9]+[smh]|-1)$"
}

// #Resolver is a nameserver's address. It goes into a root script and a
// Caddyfile, so it holds nothing either would interpret. resolverRE in
// lego/lego.go mirrors it.
#Resolver: =~"^[A-Za-z0-9.:\\[][A-Za-z0-9._:\\[\\]-]*$"

// #DNSGeneric is a DNS provider by its client's name for it, configured as
// the client documents: env sets the client's environment, and options are
// the lines of the provider's block for a client configured by one, where
// {env.NAME} reads a variable, so no secret is written to it.
#DNSGeneric: {
	provider: =~"^[a-z0-9_]+$"
	env?: [=~"^[A-Z_][A-Z0-9_]*$"]:    #EnvValue
	options?: [=~"^[a-z][a-z0-9_]*$"]: =~"^[^\\s\"]+$"
}

// #EnvValue is an environment variable's value: text, on one line, or a
// secret, which hmac replaces with hex(HMAC-SHA256(secret, hmac)) and bcrypt
// then with its bcrypt hash, such as a password derived per client from one
// key. Each excludes the other's fields. A secret in lego's environment must
// be on one line too, which hl checks once it resolves it.
#EnvValue: {
	text: =~"^[^\\r\\n\\x00]*$"
	op?:  _|_
	env?: _|_
} | {
	schema.#Secret
	hmac?:   string
	bcrypt?: true
	text?:   _|_
}
