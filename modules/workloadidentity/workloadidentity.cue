package workloadidentity

// #WorkloadIdentity is what every workload identity shares: the service's
// processes get a SPIFFE ID, spiffe://<trust domain>/svc/<name>, and prove
// it with SVIDs. A service's workloadidentity field adds one key naming
// what issues them, such as spire.
#WorkloadIdentity: {
	// DNS SANs of its X.509-SVIDs, for a caller that checks the name it
	// dialed against the certificate rather than the SPIFFE ID. The first
	// is also the certificate's common name.
	dnsNames?: [=~"^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$", ...=~"^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$"]
}
