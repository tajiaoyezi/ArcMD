package spacegit

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

func TestProblemOf(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		err  error
		want Problem
	}{
		{nil, ProblemOther},
		{errors.New("something else"), ProblemOther},
		{transport.ErrAuthenticationRequired, ProblemLogin},
		{fmt.Errorf("push: %w", transport.ErrAuthorizationFailed), ProblemLogin},
		{errors.New("ssh: handshake failed: ssh: unable to authenticate, attempted methods [none publickey]"), ProblemLogin},
		{errors.New("ssh: handshake failed: knownhosts: key is unknown"), ProblemHostKey},
		{errors.New("ssh: this private key is passphrase protected"), ProblemSSHKey},
		{transport.ErrRepositoryNotFound, ProblemNotFound},
		{git.ErrRemoteNotFound, ProblemNotFound},
		{git.ErrNonFastForwardUpdate, ProblemBehind},
		{context.DeadlineExceeded, ProblemTimeout},
		{&net.OpError{Op: "dial", Err: errors.New("refused")}, ProblemUnreachable},
		{errors.New("ssh: handshake failed: EOF"), ProblemUnreachable},
		{errors.New("write tcp 10.0.0.2:51000->10.0.0.9:443: wsasend: An existing connection was forcibly closed by the remote host."), ProblemUnreachable},
		{fmt.Errorf("get: %w", &net.DNSError{Err: "no such host", Name: "example.invalid"}), ProblemUnreachable},
	} {
		if got := ProblemOf(c.err); got != c.want {
			t.Errorf("%v: %d, want %d", c.err, got, c.want)
		}
	}
}

func TestProblemOfAMissingKeyFile(t *testing.T) {
	t.Parallel()
	a, _ := remotePair(t)
	_, err := Push(context.Background(), a, RemoteConfig{Name: "origin", AuthType: AuthSSHKey, SSHKeyPath: filepath.Join(t.TempDir(), "id_ed25519")})
	if got := ProblemOf(err); got != ProblemSSHKey {
		t.Fatalf("%v: %d", err, got)
	}
}

func TestProblemOfMissingRemote(t *testing.T) {
	t.Parallel()
	a, _ := remotePair(t)
	must(t, SetRemote(a, "origin", filepath.Join(t.TempDir(), "gone.git")))
	_, err := Push(context.Background(), a, RemoteConfig{Name: "origin"})
	if got := ProblemOf(err); got != ProblemNotFound {
		t.Fatalf("%v: %d", err, got)
	}
}

// A connection can end in the middle, as on a train.
func TestProblemOfAConnectionThatIsCut(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	defer server.Close()
	a, _ := remotePair(t)
	must(t, SetRemote(a, "origin", server.URL+"/notes.git"))
	_, err := Push(context.Background(), a, RemoteConfig{Name: "origin"})
	if got := ProblemOf(err); got != ProblemUnreachable {
		t.Fatalf("%v: %d", err, got)
	}
}
