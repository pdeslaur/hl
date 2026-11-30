package spire

import "github.com/pdeslaur/hl/pod"

// BrokerSidecar returns a sidecar of service, named <service>-<name>,
// running image, acting through the cloudflare-sts broker at brokerURL as
// profile with the service's JWT-SVIDs, which it fetches from the host's
// SPIRE agent, through the socket's directory mounted read-only and not
// relabeled.
func BrokerSidecar(service, name, image, brokerURL, profile string) *pod.Container {
	return &pod.Container{
		Image:          image,
		AutoUpdate:     "registry",
		Name:           service + "-" + name,
		DropCapability: []string{"ALL"},
		Environment: []string{
			"BROKER_URL=" + brokerURL,
			pod.QuoteEnv("PROFILE=" + profile),
			"SPIFFE_ENDPOINT_SOCKET=unix://" + SocketDir + "/api.sock",
		},
		Group:           "10001",
		NoNewPrivileges: true,
		// It exits when the broker refuses it, so it retries slower than
		// systemd's start limit, 5 starts in 10s.
		RestartSec: "5s",
		User:       "10001",
		Volume:     []string{SocketDir + ":" + SocketDir + ":ro"},
	}
}
