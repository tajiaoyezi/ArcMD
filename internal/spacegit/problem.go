package spacegit

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

// Problem is why a remote could not be used, as far as the user can do
// something about it.
type Problem uint8

const (
	ProblemOther Problem = iota
	ProblemLogin
	ProblemSSHKey   // the private key cannot be read, or its passphrase is wrong
	ProblemHostKey  // the server is not among the known hosts
	ProblemNotFound // no repository at the address, or no address
	ProblemTimeout
	ProblemUnreachable // or the connection was cut
	ProblemBehind      // the remote has commits this machine does not
)

// ProblemOf sorts an error of Push, Pull, Fetch or RemoteMoved.
func ProblemOf(err error) Problem {
	var dns *net.DNSError
	var op *net.OpError
	text := ""
	if err != nil {
		text = strings.ToLower(err.Error())
	}
	has := func(parts ...string) bool {
		for _, p := range parts {
			if strings.Contains(text, p) {
				return true
			}
		}
		return false
	}
	switch {
	case err == nil:
		return ProblemOther
	case errors.Is(err, transport.ErrAuthenticationRequired), errors.Is(err, transport.ErrAuthorizationFailed),
		errors.Is(err, transport.ErrInvalidAuthMethod), has("unable to authenticate", "status code: 401", "status code: 403"):
		return ProblemLogin
	case has("knownhosts", "known_hosts", "host key"):
		return ProblemHostKey
	case has("ssh key path", "private key", "passphrase", "x509: decryption", "ssh: no key found", "cannot decode"):
		return ProblemSSHKey
	case errors.Is(err, git.ErrRemoteNotFound), errors.Is(err, transport.ErrRepositoryNotFound), has("repository not found", "repository does not exist"):
		return ProblemNotFound
	case errors.Is(err, git.ErrNonFastForwardUpdate), has("non-fast-forward", "fetch first"):
		return ProblemBehind
	case errors.Is(err, context.DeadlineExceeded), has("i/o timeout", "tls handshake timeout"):
		return ProblemTimeout
	case errors.As(err, &dns), errors.As(err, &op), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		has("no such host", "connection refused", "connection reset", "forcibly closed", "unreachable", ": eof", "unexpected eof"):
		return ProblemUnreachable
	}
	return ProblemOther
}
