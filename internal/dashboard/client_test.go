package dashboard

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spiffe/go-spiffe/v2/bundle/x509bundle"
	"github.com/spiffe/go-spiffe/v2/spiffeid"
	"github.com/spiffe/go-spiffe/v2/spiffetls/tlsconfig"
	"github.com/spiffe/go-spiffe/v2/svid/x509svid"

	"github.com/pdeslaur/hl/internal/hlet"
	"github.com/pdeslaur/hl/internal/wire"
)

var testDomain = spiffeid.RequireTrustDomainFromString("example.com")

// testCA signs the SVIDs of testDomain.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newTestCA(t *testing.T) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test CA"},
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	return &testCA{cert: createCert(t, tmpl, tmpl, key, key), key: key}
}

func (ca *testCA) bundle() *x509bundle.Bundle {
	return x509bundle.FromX509Authorities(testDomain, []*x509.Certificate{ca.cert})
}

// svid returns the SVID of the workload at path, such as /host/pi01/hlet.
func (ca *testCA) svid(t *testing.T, path string) *x509svid.SVID {
	t.Helper()
	id, err := spiffeid.FromPath(testDomain, path)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := createCert(t, &x509.Certificate{
		SerialNumber: big.NewInt(2),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		URIs:         []*url.URL{id.URL()},
	}, ca.cert, key, ca.key)
	return &x509svid.SVID{ID: id, Certificates: []*x509.Certificate{cert}, PrivateKey: key}
}

func createCert(t *testing.T, tmpl, parent *x509.Certificate, key, signer *ecdsa.PrivateKey) *x509.Certificate {
	t.Helper()
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

// fakeHlet serves samples as an hlet does, those after ?since= alone, and a
// snapshot listing web.
type fakeHlet struct {
	mu      sync.Mutex
	samples []time.Time
	// fail is the path answered with a 500, whose body is still valid.
	fail string
	// queries are the queries /stats received.
	queries []string
}

func (f *fakeHlet) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body any
	switch r.URL.Path {
	case "/snapshot":
		body = wire.Snapshot{Services: map[string]wire.ServiceSnapshot{"web": healthyWeb()}}
	case "/stats":
		f.queries = append(f.queries, r.URL.RawQuery)
		// Without since, it's the zero time, which every sample is after.
		since, _ := time.Parse(time.RFC3339Nano, r.URL.Query().Get("since"))
		st := hlet.Stats{Oldest: f.samples[0]}
		for _, at := range f.samples {
			if at.After(since) {
				st.Host = append(st.Host, hlet.HostSample{Time: at})
			}
		}
		body = st
	default:
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == f.fail {
		w.WriteHeader(http.StatusInternalServerError)
	}
	json.NewEncoder(w).Encode(body)
}

// sample takes a sample at a time.
func (f *fakeHlet) sample(at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.samples = append(f.samples, at)
}

// setFail sets the path that fails from then on, or none.
func (f *fakeHlet) setFail(path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = path
}

// lastQuery returns the last query /stats received, and how many it did.
func (f *fakeHlet) lastQuery() (string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.queries) == 0 {
		return "", 0
	}
	return f.queries[len(f.queries)-1], len(f.queries)
}

// serveHlet serves f over mTLS with the SVID at path, and returns the
// dashboard's client, whose spec has pi01 at the server's address.
func serveHlet(t *testing.T, f *fakeHlet, path string) *Hlets {
	t.Helper()
	ca := newTestCA(t)
	dashboard := ca.svid(t, "/dashboard")
	srv := httptest.NewUnstartedServer(f)
	addr := srv.Listener.Addr().(*net.TCPAddr)
	// StartTLS would serve httptest's own certificate instead of the SVID.
	srv.Listener = tls.NewListener(srv.Listener,
		tlsconfig.MTLSServerConfig(ca.svid(t, path), ca.bundle(), tlsconfig.AuthorizeID(dashboard.ID)))
	srv.Start()
	t.Cleanup(srv.Close)
	return &Hlets{
		Spec:        &Spec{Port: addr.Port, Hosts: map[string]SpecHost{"pi01": {Address: addr.IP.String()}}},
		SVID:        dashboard,
		Bundle:      ca.bundle(),
		TrustDomain: testDomain,
		Timeout:     10 * time.Second,
	}
}

// checkReport checks that rep has the snapshot and the host samples at want.
func checkReport(t *testing.T, rep Report, want ...time.Time) {
	t.Helper()
	if rep.Err != nil {
		t.Fatal(rep.Err)
	}
	if _, ok := rep.Snapshot.Services["web"]; !ok {
		t.Errorf("snapshot = %+v, want web's", rep.Snapshot)
	}
	var got []time.Time
	for _, s := range rep.Stats.Host {
		got = append(got, s.Time)
	}
	if !slices.EqualFunc(got, want, time.Time.Equal) {
		t.Errorf("host samples at %v, want %v", got, want)
	}
}

// checkSince checks that /stats received n requests, the last asking for the
// samples after since.
func checkSince(t *testing.T, f *fakeHlet, n int, since time.Time) {
	t.Helper()
	want := url.Values{"since": {since.Format(time.RFC3339Nano)}}.Encode()
	if got, polls := f.lastQuery(); got != want || polls != n {
		t.Errorf("/stats received %d requests, the last with query %q, want %d and %q", polls, got, n, want)
	}
}

// sampleTimes are the times of a fakeHlet's samples, with the nanoseconds a
// real one's have.
func sampleTimes(n int) []time.Time {
	var out []time.Time
	for i := range n {
		out = append(out, t0.Add(time.Duration(i)*5*time.Second+123456789))
	}
	return out
}

// Each poll after the first asks for the samples after the newest held alone,
// and adds them to those held.
func TestHletsFetchNewSamples(t *testing.T) {
	at := sampleTimes(4)
	f := &fakeHlet{samples: at[:2:2]}
	h := serveHlet(t, f, "/host/pi01/hlet")

	checkReport(t, h.Report(t.Context(), "pi01"), at[:2]...)
	if q, n := f.lastQuery(); q != "" || n != 1 {
		t.Errorf("/stats received %d requests, the last with query %q, want 1 without a query", n, q)
	}
	f.sample(at[2])
	checkReport(t, h.Report(t.Context(), "pi01"), at[:3]...)
	checkSince(t, f, 2, at[1])
	f.sample(at[3])
	checkReport(t, h.Report(t.Context(), "pi01"), at...)
	checkSince(t, f, 3, at[2])
}

// A server with another identity of the trust domain isn't pi01's hlet.
func TestHletsRefuseOtherIdentities(t *testing.T) {
	for _, tc := range []struct{ name, path string }{
		{"another host", "/host/pi02/hlet"},
		{"another workload", "/host/pi01/other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeHlet{samples: sampleTimes(1)}
			rep := serveHlet(t, f, tc.path).Report(t.Context(), "pi01")
			// Any failure to connect is an error: check that it's the identity's.
			want := `unexpected ID "spiffe://example.com` + tc.path + `"`
			if rep.Err == nil || !strings.Contains(rep.Err.Error(), want) {
				t.Errorf("error = %v, want %s", rep.Err, want)
			}
			if rep.Snapshot != nil || rep.Stats != nil {
				t.Errorf("report has %+v and %+v, want neither", rep.Snapshot, rep.Stats)
			}
		})
	}
}

// A failed poll reports its error and changes nothing held: the next one asks
// for the same samples again, and keeps the history.
func TestHletsFailedPoll(t *testing.T) {
	for _, tc := range []struct {
		name, host, fail, want string
	}{
		{"snapshot", "pi01", "/snapshot", "/snapshot: 500"},
		{"stats", "pi01", "/stats", "/stats?since="},
		{"host not in the spec", "pi03", "", "no host pi03 in the spec"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := sampleTimes(3)
			f := &fakeHlet{samples: at[:2:2]}
			h := serveHlet(t, f, "/host/pi01/hlet")
			checkReport(t, h.Report(t.Context(), "pi01"), at[:2]...)

			f.sample(at[2])
			f.setFail(tc.fail)
			if rep := h.Report(t.Context(), tc.host); rep.Err == nil || !strings.Contains(rep.Err.Error(), tc.want) {
				t.Errorf("error = %v, want %s", rep.Err, tc.want)
			}

			f.setFail("")
			_, n := f.lastQuery()
			checkReport(t, h.Report(t.Context(), "pi01"), at...)
			checkSince(t, f, n+1, at[1])
		})
	}
}
