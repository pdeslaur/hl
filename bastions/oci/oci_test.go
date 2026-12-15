package oci

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/oracle/oci-go-sdk/v65/bastion"
	"github.com/oracle/oci-go-sdk/v65/common"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/pdeslaur/hl/bastions"
)

var now = time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)

// fake is a bastion holding sessions, which become active after a number of
// reads.
type fake struct {
	sessions map[string]*bastion.Session
	order    []string
	// reads is how many reads a new session stays CREATING for.
	reads   int
	created []bastion.CreateSessionDetails
}

func (f *fake) add(s bastion.Session) {
	if f.sessions == nil {
		f.sessions = map[string]*bastion.Session{}
	}
	f.sessions[*s.Id] = &s
	f.order = append(f.order, *s.Id)
}

func (f *fake) ListSessions(_ context.Context, r bastion.ListSessionsRequest) (bastion.ListSessionsResponse, error) {
	var resp bastion.ListSessionsResponse
	for _, id := range f.order {
		s := f.sessions[id]
		if *s.DisplayName != *r.DisplayName || string(s.LifecycleState) != string(r.SessionLifecycleState) {
			continue
		}
		resp.Items = append(resp.Items, bastion.SessionSummary{
			Id: s.Id, DisplayName: s.DisplayName, TargetResourceDetails: s.TargetResourceDetails,
			TimeCreated: s.TimeCreated, LifecycleState: s.LifecycleState, SessionTtlInSeconds: s.SessionTtlInSeconds,
		})
	}
	return resp, nil
}

func (f *fake) GetSession(_ context.Context, r bastion.GetSessionRequest) (bastion.GetSessionResponse, error) {
	s := f.sessions[*r.SessionId]
	if s.LifecycleState == bastion.SessionLifecycleStateCreating {
		if f.reads == 0 {
			s.LifecycleState = bastion.SessionLifecycleStateActive
		}
		f.reads--
	}
	return bastion.GetSessionResponse{Session: *s}, nil
}

func (f *fake) CreateSession(_ context.Context, r bastion.CreateSessionRequest) (bastion.CreateSessionResponse, error) {
	d := r.CreateSessionDetails
	f.created = append(f.created, d)
	t := d.TargetResourceDetails.(bastion.CreatePortForwardingSessionTargetResourceDetails)
	s := bastion.Session{
		Id:              new("ocid1.bastionsession.new"),
		BastionUserName: new("ocid1.bastionsession.new"),
		DisplayName:     d.DisplayName,
		KeyDetails:      d.KeyDetails,
		TargetResourceDetails: bastion.PortForwardingSessionTargetResourceDetails{
			TargetResourcePrivateIpAddress: t.TargetResourcePrivateIpAddress,
			TargetResourcePort:             t.TargetResourcePort,
		},
		TimeCreated:         &common.SDKTime{Time: now},
		SessionTtlInSeconds: d.SessionTtlInSeconds,
		LifecycleState:      bastion.SessionLifecycleStateCreating,
	}
	f.add(s)
	return bastion.CreateSessionResponse{Session: s}, nil
}

func key(t *testing.T, comment string) *agent.Key {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sp, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return &agent.Key{Format: sp.Type(), Blob: sp.Marshal(), Comment: comment}
}

// existing is an active session hl opened to ip:port with k, created ago.
func existing(id, ip string, port int, k *agent.Key, ago time.Duration) bastion.Session {
	return bastion.Session{
		Id:              new(id),
		BastionUserName: new(id),
		DisplayName:     new(displayName),
		KeyDetails:      &bastion.PublicKeyDetails{PublicKeyContent: new(k.String())},
		TargetResourceDetails: bastion.PortForwardingSessionTargetResourceDetails{
			TargetResourcePrivateIpAddress: new(ip),
			TargetResourcePort:             new(port),
		},
		TimeCreated:         &common.SDKTime{Time: now.Add(-ago)},
		SessionTtlInSeconds: new(int(ttl / time.Second)),
		LifecycleState:      bastion.SessionLifecycleStateActive,
	}
}

func TestSessionReusesAMatchingOne(t *testing.T) {
	mine, other := key(t, "mine"), key(t, "other")
	f := &fake{}
	f.add(existing("other-key", "10.20.0.10", 22, other, time.Minute))
	f.add(existing("other-ip", "10.20.0.11", 22, mine, time.Minute))
	f.add(existing("other-port", "10.20.0.10", 2222, mine, time.Minute))
	f.add(existing("expiring", "10.20.0.10", 22, mine, ttl-10*time.Minute))
	f.add(existing("match", "10.20.0.10", 22, mine, time.Hour))

	noKey := func() (ssh.PublicKey, error) {
		t.Error("made a key, want the session reused")
		return nil, errors.New("no key")
	}
	s, err := session(context.Background(), f, "ocid1.bastion.x", "10.20.0.10:22",
		[]*agent.Key{mine}, noKey, func() time.Time { return now }, 0)
	if err != nil {
		t.Fatal(err)
	}
	if *s.Id != "match" {
		t.Errorf("reused %s, want match", *s.Id)
	}
	if len(f.created) != 0 {
		t.Errorf("created %d sessions, want none", len(f.created))
	}
}

func TestSessionCreatesOneAndWaits(t *testing.T) {
	first, made := key(t, "first"), key(t, "made")
	f := &fake{reads: 2}
	f.add(existing("expiring", "10.20.0.10", 22, first, ttl-10*time.Minute))

	newKey := func() (ssh.PublicKey, error) { return ssh.ParsePublicKey(made.Blob) }
	s, err := session(context.Background(), f, "ocid1.bastion.x", "10.20.0.10:22",
		[]*agent.Key{first}, newKey, func() time.Time { return now }, 0)
	if err != nil {
		t.Fatal(err)
	}
	if s.LifecycleState != bastion.SessionLifecycleStateActive {
		t.Errorf("returned a %s session", s.LifecycleState)
	}
	if len(f.created) != 1 {
		t.Fatalf("created %d sessions, want 1", len(f.created))
	}
	d := f.created[0]
	if *d.BastionId != "ocid1.bastion.x" || *d.DisplayName != displayName || *d.SessionTtlInSeconds != 10800 {
		t.Errorf("created %s %q for %ds", *d.BastionId, *d.DisplayName, *d.SessionTtlInSeconds)
	}
	want := made.Format + " " + base64.StdEncoding.EncodeToString(made.Blob)
	if got := *d.KeyDetails.PublicKeyContent; got != want {
		t.Errorf("created with key %q, want the one made for it, %q", got, want)
	}
	target := d.TargetResourceDetails.(bastion.CreatePortForwardingSessionTargetResourceDetails)
	if *target.TargetResourcePrivateIpAddress != "10.20.0.10" || *target.TargetResourcePort != 22 {
		t.Errorf("created to %s:%d", *target.TargetResourcePrivateIpAddress, *target.TargetResourcePort)
	}
}

func TestSessionNeedsAKey(t *testing.T) {
	f := &fake{}
	noKey := func() (ssh.PublicKey, error) { return nil, errors.New("agent refused") }
	_, err := session(context.Background(), f, "ocid1.bastion.x", "10.20.0.10:22",
		nil, noKey, func() time.Time { return now }, 0)
	if err == nil || !strings.Contains(err.Error(), "agent refused") {
		t.Errorf("got %v, want the key's error", err)
	}
	if len(f.created) != 0 {
		t.Errorf("created %d sessions without a key, want none", len(f.created))
	}
}

func TestDecode(t *testing.T) {
	raw := json.RawMessage(`{"provider":"oci","id":"ocid1.bastion.oc1.iad.x","region":"us-ashburn-1","profile":"DEFAULT"}`)
	b, err := bastions.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	got := *b.(*Bastion)
	want := Bastion{ID: "ocid1.bastion.oc1.iad.x", Region: "us-ashburn-1", Profile: "DEFAULT"}
	if got != want {
		t.Errorf("decoded %+v, want %+v", got, want)
	}

	if _, err := bastions.Decode(json.RawMessage(`{"provider":"oci","id":"x","zone":"a"}`)); err == nil {
		t.Error("decoded an unknown option")
	}
	if _, err := bastions.Decode(json.RawMessage(`{"provider":"gcp"}`)); err == nil {
		t.Error("decoded an unknown provider")
	}
	if b, err := bastions.Decode(nil); b != nil || err != nil {
		t.Errorf("decoded no bastion as %v, %v", b, err)
	}
}

// expired is the API refusing an expired session token.
type expired struct{}

func (expired) Error() string           { return "NotAuthenticated" }
func (expired) GetHTTPStatusCode() int  { return http.StatusUnauthorized }
func (expired) GetMessage() string      { return "NotAuthenticated" }
func (expired) GetCode() string         { return "NotAuthenticated" }
func (expired) GetOpcRequestID() string { return "" }

// An expired token is refreshed once, and the session asked for again with
// a client reading the refreshed token.
func TestOpenSessionRefreshes(t *testing.T) {
	var clients, refreshes, finds int
	client := func() (sessions, error) { clients++; return &fake{}, nil }
	refresh := func(_ context.Context, profile string) error {
		if profile != "DEFAULT" {
			t.Errorf("refreshed %s, want DEFAULT", profile)
		}
		refreshes++
		return nil
	}
	want := &bastion.Session{}
	find := func(sessions) (*bastion.Session, error) {
		finds++
		if finds == 1 {
			return nil, expired{}
		}
		return want, nil
	}
	s, err := openSession(context.Background(), "DEFAULT", client, refresh, find)
	if err != nil {
		t.Fatal(err)
	}
	if s != want || clients != 2 || refreshes != 1 || finds != 2 {
		t.Errorf("session %p, %d clients, %d refreshes, %d finds; want %p, 2, 1, 2", s, clients, refreshes, finds, want)
	}
}

// A token that doesn't refresh, a day after signing in, says to sign in
// again; one still refused once refreshed isn't refreshed again.
func TestOpenSessionSignInAgain(t *testing.T) {
	client := func() (sessions, error) { return &fake{}, nil }
	refused := func(sessions) (*bastion.Session, error) { return nil, expired{} }

	stale := func(context.Context, string) error { return errors.New("session is no longer valid") }
	if _, err := openSession(context.Background(), "DEFAULT", client, stale, refused); err == nil ||
		!strings.Contains(err.Error(), "oci session authenticate --profile-name DEFAULT") {
		t.Errorf("err = %v, want it to say to sign in", err)
	}

	refreshes := 0
	refresh := func(context.Context, string) error { refreshes++; return nil }
	if _, err := openSession(context.Background(), "DEFAULT", client, refresh, refused); err == nil ||
		!strings.Contains(err.Error(), "even refreshed") {
		t.Errorf("err = %v, want it refused even refreshed", err)
	}
	if refreshes != 1 {
		t.Errorf("%d refreshes, want 1", refreshes)
	}
}

// Other errors aren't refreshed.
func TestOpenSessionOtherErrors(t *testing.T) {
	client := func() (sessions, error) { return &fake{}, nil }
	refresh := func(context.Context, string) error { t.Error("refreshed"); return nil }
	broken := errors.New("broken")
	if _, err := openSession(context.Background(), "DEFAULT", client, refresh,
		func(sessions) (*bastion.Session, error) { return nil, broken }); !errors.Is(err, broken) {
		t.Errorf("err = %v, want broken", err)
	}
}
