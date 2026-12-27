package spacegit

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net"
	stdhttp "net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-git/go-billy/v5/osfs"
	"github.com/go-git/go-git/v5/plumbing/format/pktline"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/server"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// overHTTP serves the remote of root over HTTP and has root use that. hold runs
// once the remote knows what is wanted from it or is sent to it.
func overHTTP(t *testing.T, root string, hold func(r *stdhttp.Request)) {
	t.Helper()
	st, err := Status(root)
	must(t, err)
	ep, err := transport.NewEndpoint(st.RemoteURL)
	must(t, err)
	srv := httptest.NewServer(stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		_, service, _ := strings.Cut(r.URL.Path, "/notes.git/")
		if service == "info/refs" {
			service = r.URL.Query().Get("service")
		}
		// The server notices that a client left once it has read everything.
		sent, err := io.ReadAll(r.Body)
		var up transport.UploadPackSession
		var down transport.ReceivePackSession
		var both interface {
			AdvertisedReferencesContext(context.Context) (*packp.AdvRefs, error)
		}
		if err != nil {
			return
		}
		if service == "git-upload-pack" {
			up, err = server.DefaultServer.NewUploadPackSession(ep, nil)
			both = up
		} else {
			down, err = server.DefaultServer.NewReceivePackSession(ep, nil)
			both = down
		}
		var out interface{ Encode(io.Writer) error }
		switch {
		case err != nil:
		case r.Method == stdhttp.MethodGet:
			w.Header().Set("Content-Type", "application/x-"+service+"-advertisement")
			e := pktline.NewEncoder(w)
			_ = e.EncodeString("# service=" + service + "\n")
			_ = e.Flush()
			out, err = both.AdvertisedReferencesContext(r.Context())
		case up != nil:
			req := packp.NewUploadPackRequest()
			if err = req.Decode(bytes.NewReader(sent)); err == nil {
				hold(r)
				out, err = up.UploadPack(r.Context(), req)
			}
		default:
			req := packp.NewReferenceUpdateRequest()
			if err = req.Decode(bytes.NewReader(sent)); err == nil {
				hold(r)
				out, err = down.ReceivePack(r.Context(), req)
			}
		}
		if err == nil {
			err = out.Encode(w)
		}
		if err != nil && r.Context().Err() == nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	must(t, SetRemote(root, "origin", srv.URL+"/notes.git"))
}

func TestOnlySilenceEndsALink(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		// Each piece comes late, but it comes.
		began := time.Now()
		must(t, overLink(t.Context(), func(ctx context.Context, _ *link) error {
			req, err := stdhttp.NewRequestWithContext(ctx, stdhttp.MethodGet, "http://example.invalid", nil)
			must(t, err)
			res, err := linkTransport{slowly{}}.RoundTrip(req)
			must(t, err)
			_, err = io.Copy(io.Discard, res.Body)
			must(t, err)
			return ctx.Err()
		}))
		if took := time.Since(began); took < 5*linkSilence {
			t.Fatalf("it was over after %s", took)
		}
		// Of a remote in a folder only what is written shows.
		must(t, overLink(t.Context(), func(ctx context.Context, l *link) error {
			files := &linkFiles{Filesystem: osfs.New(dir), link: l}
			defer files.clean()
			f, err := files.TempFile("", "tmp_pack_")
			must(t, err)
			for range 10 {
				time.Sleep(linkSilence * 9 / 10)
				_, err := f.Write([]byte{1})
				must(t, err)
			}
			return ctx.Err()
		}))
		began = time.Now()
		err := overLink(t.Context(), func(ctx context.Context, _ *link) error {
			<-ctx.Done()
			return errors.New("closed")
		})
		if took := time.Since(began); !errors.Is(err, context.DeadlineExceeded) || took != linkSilence {
			t.Fatalf("after %s: %v", took, err)
		}
	})
}

// slowly answers with ten bytes, each of which takes most of the time a link
// may be silent.
type slowly struct{}

func (slowly) RoundTrip(*stdhttp.Request) (*stdhttp.Response, error) {
	body, w := io.Pipe()
	go func() {
		for range 10 {
			time.Sleep(linkSilence * 9 / 10)
			_, _ = w.Write([]byte{1})
		}
		_ = w.Close()
	}()
	return &stdhttp.Response{Body: body}, nil
}

func TestSilentRemote(t *testing.T) {
	a, b := remotePair(t)
	overHTTP(t, b, func(r *stdhttp.Request) { <-r.Context().Done() })
	// Only what has to give up gets so little time. A busy computer may need
	// more for the rest.
	givesUp := func(what string, work func() error) {
		t.Helper()
		defer func(was time.Duration) { linkSilence = was }(linkSilence)
		linkSilence = 200 * time.Millisecond
		if err := work(); ProblemOf(err) != ProblemTimeout {
			t.Fatalf("%s: %v", what, err)
		}
	}
	commitFile(t, b, "mine.md", "mine\n", "Mine")
	givesUp("push", func() error { _, err := Push(t.Context(), b, RemoteConfig{}); return err })
	commitFile(t, a, "new.md", "new\n", "New")
	push(t, a)
	givesUp("pull", func() error { _, err := Pull(t.Context(), b, RemoteConfig{}); return err })
}

// A slow remote is no reason to wait with anything else.
func TestTheRepositoryIsFreeDuringTransfers(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	commitFile(t, a, "new.md", "new\n", "New")
	push(t, a)
	overHTTP(t, b, func(r *stdhttp.Request) {
		// b commits while the remote still thinks about it.
		commitFile(t, b, r.Header.Get("Content-Type")[len("application/x-git-"):]+".md", "mine\n", "Mine")
	})
	if res := pull(t, b); !res.AutoMerged {
		t.Fatalf("pull: %+v", res)
	}
	before := headOf(t, b)
	push(t, b)
	if tl := timeline(t, b, 0); tl.Ahead != 1 || tl.Behind != 0 {
		t.Fatalf("ahead %d, behind %d, want the commit made during the push to be left", tl.Ahead, tl.Behind)
	}
	if pull(t, a); headOf(t, a) != before {
		t.Fatalf("pushed %s, want %s", headOf(t, a), before)
	}
}

// Two of them can overlap. What the later one heard is newer.
func TestAnEarlierFetchTakesNothingBack(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	st, err := Status(b)
	must(t, err)
	commitFile(t, a, "new.md", "new\n", "New")
	push(t, a)
	first := true
	overHTTP(t, b, func(*stdhttp.Request) {
		if !first {
			return
		}
		first = false
		commitFile(t, a, "new.md", "newer\n", "Newer")
		push(t, a)
		must(t, Fetch(t.Context(), b, RemoteConfig{}))
	})
	must(t, Fetch(t.Context(), b, RemoteConfig{}))
	if tl := timeline(t, b, 0); tl.Behind != 2 {
		t.Fatalf("behind by %d of %s, want 2", tl.Behind, st.RemoteURL)
	}
}

// testKey makes a private key for SSH.
func testKey(t *testing.T) string {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	must(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// A connection over SSH ends when it is canceled or silent, as others do.
func TestSilentRemoteOverSSH(t *testing.T) {
	defer func(was time.Duration) { linkSilence = was }(linkSilence)
	config := gitssh.DefaultSSHConfig
	gitssh.DefaultSSHConfig = nil // that of whoever runs the test
	defer func() { gitssh.DefaultSSHConfig = config }()
	hosts := filepath.Join(t.TempDir(), "known_hosts")
	must(t, os.WriteFile(hosts, nil, 0o600))
	t.Setenv("SSH_KNOWN_HOSTS", hosts)
	cfg := RemoteConfig{AuthType: AuthSSHKey, SSHKeyPEM: testKey(t)}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	defer ln.Close()
	came := make(chan net.Conn, 2)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			came <- conn
		}
	}()
	root, _ := remotePair(t)
	must(t, SetRemote(root, "origin", "ssh://git@"+ln.Addr().String()+"/notes.git"))

	ctx, cancel := context.WithCancel(t.Context())
	go func() { defer cancel(); defer (<-came).Close() }()
	if err := Fetch(ctx, root, cfg); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	linkSilence = 200 * time.Millisecond
	if _, err := Push(t.Context(), root, cfg); ProblemOf(err) != ProblemTimeout {
		t.Fatalf("silent: %v", err)
	}
	(<-came).Close()
}

// A server has a key of each kind, but ssh writes down only one of them when it
// connects for the first time. That one is enough, and no other is trusted.
func TestServerKnownByOneOfItsKeys(t *testing.T) {
	config := gitssh.DefaultSSHConfig
	gitssh.DefaultSSHConfig = nil // that of whoever runs the test
	defer func() { gitssh.DefaultSSHConfig = config }()
	newKeys := func() (ed, ec ssh.Signer) {
		_, edKey, err := ed25519.GenerateKey(rand.Reader)
		must(t, err)
		ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		must(t, err)
		ed, err = ssh.NewSignerFromKey(edKey)
		must(t, err)
		ec, err = ssh.NewSignerFromKey(ecKey)
		must(t, err)
		return ed, ec
	}
	ed, ec := newKeys()
	otherEd, otherEc := newKeys()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	defer ln.Close()
	server := &ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) { return nil, nil }}
	server.AddHostKey(ed)
	server.AddHostKey(ec)
	came := make(chan bool, 1) // whether the one who connected took the server and logged in
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			c, _, _, err := ssh.NewServerConn(conn, server)
			if err == nil {
				c.Close()
			}
			conn.Close()
			came <- err == nil
		}
	}()

	for name, tc := range map[string]struct {
		known []ssh.Signer
		taken bool
	}{
		"ed25519":             {[]ssh.Signer{ed}, true},
		"ecdsa":               {[]ssh.Signer{ec}, true},
		"both":                {[]ssh.Signer{ed, ec}, true},
		"none":                {nil, false},
		"another ed25519":     {[]ssh.Signer{otherEd}, false},
		"another ecdsa":       {[]ssh.Signer{otherEc}, false},
		"another one of each": {[]ssh.Signer{otherEd, otherEc}, false},
	} {
		t.Run(name, func(t *testing.T) {
			var lines strings.Builder
			for _, key := range tc.known {
				lines.WriteString(knownhosts.Line([]string{knownhosts.Normalize(ln.Addr().String())}, key.PublicKey()) + "\n")
			}
			hosts := filepath.Join(t.TempDir(), "known_hosts")
			must(t, os.WriteFile(hosts, []byte(lines.String()), 0o600))
			t.Setenv("SSH_KNOWN_HOSTS", hosts)
			err := TestRemote(t.Context(), RemoteConfig{URL: "ssh://git@" + ln.Addr().String() + "/notes.git", AuthType: AuthSSHKey, SSHKeyPEM: testKey(t)})
			if taken := <-came; taken != tc.taken {
				t.Fatalf("logged in %v, want %v: %v", taken, tc.taken, err)
			}
			if refused := ProblemOf(err) == ProblemHostKey; refused == tc.taken {
				t.Fatalf("the server is not known: %v, got %v", refused, err)
			}
		})
	}
}
