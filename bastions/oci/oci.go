// Package oci reaches hosts through an OCI Bastion: a port-forwarding session
// to the host's SSH port, which hl opens itself, then SSH to the bastion and a
// direct-tcpip channel through it. It signs its API requests with the session
// token of a ~/.oci/config profile, which oci session authenticate writes.
package oci

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/chainguard-dev/clog"
	"github.com/oracle/oci-go-sdk/v65/bastion"
	"github.com/oracle/oci-go-sdk/v65/common"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/pdeslaur/hl/bastions"
)

func init() {
	bastions.Register("oci", func() bastions.Bastion { return new(Bastion) })
}

// Bastion is an OCI Bastion in a region, whose subnet reaches the host.
type Bastion struct {
	ID      string `json:"id"`
	Region  string `json:"region"`
	Profile string `json:"profile"`
}

const (
	// displayName marks the sessions hl opens, the only ones it reuses.
	displayName = "hl"
	// ttl is the longest session a bastion allows.
	ttl = 3 * time.Hour
	// minRemaining is how long a session must still last to be reused: longer
	// than an apply.
	minRemaining = 30 * time.Minute
	// activation bounds the wait for a new session, which takes about a
	// minute to become active.
	activation = 3 * time.Minute
	// propagation is how long after its creation a session may still be
	// refused, its key not yet on the bastion host.
	propagation = 2 * time.Minute
)

// Dial opens a session to addr, or reuses one, and connects through it.
func (b *Bastion) Dial(ctx context.Context, addr string, auth bastions.SSH) (net.Conn, error) {
	keys, err := auth.Keys()
	if err != nil {
		return nil, fmt.Errorf("listing the SSH agent's keys: %w", err)
	}
	newKey := func() (ssh.PublicKey, error) { return sessionKey(auth) }
	s, err := openSession(ctx, b.Profile, b.client, refreshToken, func(api sessions) (*bastion.Session, error) {
		return session(ctx, api, b.ID, addr, keys, newKey, time.Now, 5*time.Second)
	})
	if err != nil {
		return nil, err
	}
	// A session's key reaches the bastion host some seconds after it's
	// active: until then, logging in fails, so a young session is retried.
	young := time.Now().Add(-propagation)
	for {
		conn, err := connect(ctx, b.Region, *s.BastionUserName, addr, auth)
		if err == nil || s.TimeCreated == nil || s.TimeCreated.Before(young) {
			return conn, err
		}
		clog.FromContext(ctx).Debug("retrying a young bastion session", "error", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(5 * time.Second):
		}
		young = time.Now().Add(-propagation)
	}
}

// client returns the Bastion API's client for the bastion's region, signing
// with the profile's session token.
func (b *Bastion) client() (sessions, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	provider, err := common.ConfigurationProviderForSessionTokenWithProfile(
		filepath.Join(home, ".oci", "config"), b.Profile, "")
	if err != nil {
		return nil, fmt.Errorf("OCI profile %s: %w", b.Profile, err)
	}
	c, err := bastion.NewBastionClientWithConfigurationProvider(provider)
	if err != nil {
		return nil, fmt.Errorf("OCI profile %s: %w (sign in with oci session authenticate)", b.Profile, err)
	}
	c.SetRegion(b.Region)
	return c, nil
}

// openSession finds or opens a session with find, through client's API. A
// profile's session token lasts an hour and refreshes within a day of
// signing in: an expired one is refreshed once, with refresh, and find
// called again.
func openSession(ctx context.Context, profile string, client func() (sessions, error),
	refresh func(context.Context, string) error, find func(sessions) (*bastion.Session, error)) (*bastion.Session, error) {
	api, err := client()
	if err != nil {
		return nil, err
	}
	s, err := find(api)
	if !unauthorized(err) {
		return s, err
	}
	clog.FromContext(ctx).Info("refreshing the OCI session token", "profile", profile)
	if rerr := refresh(ctx, profile); rerr != nil {
		return nil, fmt.Errorf("OCI profile %s's session token is expired and doesn't refresh, a day after signing in: "+
			"oci session authenticate --profile-name %[1]s: %w", profile, rerr)
	}
	if api, err = client(); err != nil {
		return nil, err
	}
	s, err = find(api)
	if unauthorized(err) {
		return nil, fmt.Errorf("OCI profile %s's session token is invalid, even refreshed: "+
			"oci session authenticate --profile-name %[1]s: %w", profile, err)
	}
	return s, err
}

// unauthorized reports whether err is the API refusing the session token.
func unauthorized(err error) bool {
	var failure common.ServiceError
	return errors.As(err, &failure) && failure.GetHTTPStatusCode() == http.StatusUnauthorized
}

// refreshMu keeps concurrent dials from rewriting the token at once.
var refreshMu sync.Mutex

// refreshToken refreshes the profile's session token with the oci CLI, which
// rewrites it in ~/.oci.
func refreshToken(ctx context.Context, profile string) error {
	refreshMu.Lock()
	defer refreshMu.Unlock()
	out, err := exec.CommandContext(ctx, "oci", "session", "refresh", "--profile", profile).CombinedOutput()
	if err != nil {
		return fmt.Errorf("oci session refresh: %w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

// sessions is the part of the Bastion API hl uses.
type sessions interface {
	ListSessions(context.Context, bastion.ListSessionsRequest) (bastion.ListSessionsResponse, error)
	GetSession(context.Context, bastion.GetSessionRequest) (bastion.GetSessionResponse, error)
	CreateSession(context.Context, bastion.CreateSessionRequest) (bastion.CreateSessionResponse, error)
}

// sessionKey generates a key for a new session and adds it to the agent for
// as long as the session lasts. The bastion refuses security keys, so a
// session can't use the agent's own: this key only logs in to the bastion,
// and the host behind it still checks the agent's keys. Kept in the agent, it
// never touches the disk, and later runs and ssh through hl host ssh-proxy find it
// to reuse the session.
func sessionKey(auth bastions.SSH) (ssh.PublicKey, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	err = auth.Add(agent.AddedKey{
		PrivateKey:   priv,
		Comment:      "hl: OCI Bastion session",
		LifetimeSecs: uint32(ttl / time.Second),
	})
	if err != nil {
		return nil, fmt.Errorf("adding a bastion session's key to the SSH agent: %w", err)
	}
	return ssh.NewPublicKey(pub)
}

// session returns an active port-forwarding session to addr made with one of
// keys, lasting at least minRemaining more, or creates one with a key from
// newKey and waits, polling every poll, until it's active.
func session(ctx context.Context, api sessions, bastionID, addr string, keys []*agent.Key,
	newKey func() (ssh.PublicKey, error), now func() time.Time, poll time.Duration) (*bastion.Session, error) {
	ip, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return nil, err
	}

	var page *string
	for {
		resp, err := api.ListSessions(ctx, bastion.ListSessionsRequest{
			BastionId:             &bastionID,
			DisplayName:           new(displayName),
			SessionLifecycleState: bastion.ListSessionsSessionLifecycleStateActive,
			Page:                  page,
		})
		if err != nil {
			return nil, fmt.Errorf("listing bastion sessions: %w", err)
		}
		for _, sum := range resp.Items {
			if !targets(sum.TargetResourceDetails, ip, port) ||
				expiry(sum.TimeCreated, sum.SessionTtlInSeconds).Sub(now()) < minRemaining {
				continue
			}
			got, err := api.GetSession(ctx, bastion.GetSessionRequest{SessionId: sum.Id})
			if err != nil {
				return nil, fmt.Errorf("reading bastion session %s: %w", *sum.Id, err)
			}
			if madeWith(got.Session, keys) {
				clog.FromContext(ctx).Debug("reusing bastion session", "session", *sum.Id)
				return &got.Session, nil
			}
		}
		if page = resp.OpcNextPage; page == nil {
			break
		}
	}

	key, err := newKey()
	if err != nil {
		return nil, err
	}
	created, err := api.CreateSession(ctx, bastion.CreateSessionRequest{
		BastionId:           &bastionID,
		DisplayName:         new(displayName),
		KeyType:             bastion.CreateSessionDetailsKeyTypePub,
		KeyDetails:          &bastion.PublicKeyDetails{PublicKeyContent: new(string(bytes.TrimSpace(ssh.MarshalAuthorizedKey(key))))},
		SessionTtlInSeconds: new(int(ttl / time.Second)),
		TargetResourceDetails: bastion.CreatePortForwardingSessionTargetResourceDetails{
			TargetResourcePrivateIpAddress: &ip,
			TargetResourcePort:             &port,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("creating a bastion session: %w", err)
	}
	id := *created.Id
	clog.FromContext(ctx).Info("opening a bastion session", "session", id)

	ctx, cancel := context.WithTimeout(ctx, activation)
	defer cancel()
	for {
		got, err := api.GetSession(ctx, bastion.GetSessionRequest{SessionId: &id})
		if err != nil {
			return nil, fmt.Errorf("reading bastion session %s: %w", id, err)
		}
		switch got.LifecycleState {
		case bastion.SessionLifecycleStateActive:
			return &got.Session, nil
		case bastion.SessionLifecycleStateCreating:
		default:
			details := ""
			if got.LifecycleDetails != nil {
				details = ": " + *got.LifecycleDetails
			}
			return nil, fmt.Errorf("bastion session %s is %s%s", id, got.LifecycleState, details)
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("waiting for bastion session %s: %w", id, ctx.Err())
		case <-time.After(poll):
		}
	}
}

// targets reports whether a session forwards to ip and port.
func targets(d bastion.TargetResourceDetails, ip string, port int) bool {
	var t bastion.PortForwardingSessionTargetResourceDetails
	switch d := d.(type) {
	case bastion.PortForwardingSessionTargetResourceDetails:
		t = d
	case *bastion.PortForwardingSessionTargetResourceDetails:
		t = *d
	default:
		return false
	}
	return t.TargetResourcePrivateIpAddress != nil && *t.TargetResourcePrivateIpAddress == ip &&
		t.TargetResourcePort != nil && *t.TargetResourcePort == port
}

// expiry is when a session ends.
func expiry(created *common.SDKTime, ttl *int) time.Time {
	if created == nil || ttl == nil {
		return time.Time{}
	}
	return created.Add(time.Duration(*ttl) * time.Second)
}

// madeWith reports whether a session's key is one of keys.
func madeWith(s bastion.Session, keys []*agent.Key) bool {
	if s.KeyDetails == nil || s.KeyDetails.PublicKeyContent == nil {
		return false
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(*s.KeyDetails.PublicKeyContent))
	if err != nil {
		return false
	}
	for _, k := range keys {
		if bytes.Equal(k.Blob, pub.Marshal()) {
			return true
		}
	}
	return false
}

// connect logs in to the region's bastion host as the session's user, and
// opens a channel to addr through it. Closing the connection logs out.
func connect(ctx context.Context, region, user, addr string, auth bastions.SSH) (net.Conn, error) {
	host := net.JoinHostPort("host.bastion."+region+".oci.oraclecloud.com", "22")
	var d net.Dialer
	tcp, err := d.DialContext(ctx, "tcp", host)
	if err != nil {
		return nil, err
	}
	c, chans, reqs, err := ssh.NewClientConn(tcp, host, auth.Config(user, host))
	if err != nil {
		tcp.Close()
		return nil, fmt.Errorf("ssh %s: %w", host, err)
	}
	client := ssh.NewClient(c, chans, reqs)
	conn, err := client.DialContext(ctx, "tcp", addr)
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("forwarding to %s through %s: %w", addr, host, err)
	}
	return &tunnel{Conn: conn, client: client}, nil
}

// tunnel is a channel through the bastion, closing the bastion's connection
// with it.
type tunnel struct {
	net.Conn
	client *ssh.Client
}

func (t *tunnel) Close() error {
	err := t.Conn.Close()
	t.client.Close()
	return err
}
