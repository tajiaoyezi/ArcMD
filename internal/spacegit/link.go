package spacegit

import (
	"context"
	"errors"
	"io"
	"maps"
	"net"
	stdhttp "net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Ciao1019/ArcMD/internal/sysproxy"
	"github.com/go-git/go-billy/v5"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/capability"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"github.com/go-git/go-git/v5/storage/memory"
	"golang.org/x/net/proxy"
)

// linkSilence is how long a remote may say nothing before it counts as gone.
// How long a push or a pull takes in all is not limited: the first one can
// have a lot to carry.
var linkSilence = time.Minute

// link knows when something last came of the work with a remote.
type link struct {
	start time.Time
	last  atomic.Int64 // since start
	here  *linkStorer  // the repository, for a push or a fetch
}

func (l *link) alive() { l.last.Store(int64(time.Since(l.start))) }

type linkKey struct{}

// overLink runs work, which talks to a remote, until it is done, ctx ends or
// the remote has been silent for linkSilence.
func overLink(ctx context.Context, work func(ctx context.Context, l *link) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	l := &link{start: time.Now()}
	go func() {
		for left := linkSilence; left > 0; left = linkSilence - time.Since(l.start) + time.Duration(l.last.Load()) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(left):
			}
		}
		cancel(context.DeadlineExceeded)
	}()
	err := work(context.WithValue(ctx, linkKey{}, l), l)
	if cause := context.Cause(ctx); err != nil && cause != nil {
		return cause
	}
	return err
}

// linkTransport is HTTP that tells the link of a request what it sends and
// receives.
type linkTransport struct{ stdhttp.RoundTripper }

func (t linkTransport) RoundTrip(req *stdhttp.Request) (*stdhttp.Response, error) {
	l, _ := req.Context().Value(linkKey{}).(*link)
	if l == nil {
		return t.RoundTripper.RoundTrip(req)
	}
	l.alive()
	if req.Body != nil {
		req = req.Clone(req.Context())
		req.Body = linkBody{req.Body, l}
	}
	res, err := t.RoundTripper.RoundTrip(req)
	if err == nil {
		l.alive()
		res.Body = linkBody{res.Body, l}
	}
	return res, err
}

type linkBody struct {
	io.ReadCloser
	link *link
}

func (b linkBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.link.alive()
	return n, err
}

// linkConn is a connection over SSH. It ends with the context of its link.
type linkConn struct {
	net.Conn
	link *link
	stop func() bool
}

func (c *linkConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.link.alive()
	return n, err
}

func (c *linkConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.link.alive()
	return n, err
}

func (c *linkConn) Close() error {
	c.stop()
	return c.Conn.Close()
}

// linkDialer connects over SSH for the time of a context.
type linkDialer struct{ ctx context.Context }

func (d linkDialer) Dial(network, addr string) (net.Conn, error) {
	return d.DialContext(d.ctx, network, addr)
}

func (d linkDialer) DialContext(_ context.Context, network, addr string) (net.Conn, error) {
	conn, err := proxy.Dial(d.ctx, network, addr)
	if err != nil {
		return nil, err
	}
	l := d.ctx.Value(linkKey{}).(*link)
	l.alive()
	return &linkConn{conn, l, context.AfterFunc(d.ctx, func() { conn.Close() })}, nil
}

const linkScheme = "arcmd-link"

var (
	installLinks sync.Once
	sshLinks     sync.Map // contexts by the number in the address of their proxy
	sshLinkCount atomic.Uint64
)

func installTransports() {
	installLinks.Do(func() {
		tr := &stdhttp.Transport{}
		if base, ok := stdhttp.DefaultTransport.(*stdhttp.Transport); ok && base != nil {
			tr = base.Clone()
		}
		tr.Proxy = sysproxy.Proxy
		overHTTP := http.NewClient(&stdhttp.Client{Transport: linkTransport{tr}})
		client.InstallProtocol("http", overHTTP)
		client.InstallProtocol("https", overHTTP)
		for scheme, t := range client.Protocols {
			client.InstallProtocol(scheme, cutTransport{t})
		}
		proxy.RegisterDialerType(linkScheme, func(u *url.URL, _ proxy.Dialer) (proxy.Dialer, error) {
			ctx, ok := sshLinks.Load(u.Host)
			if !ok {
				return nil, errors.New("the link is over")
			}
			return linkDialer{ctx.(context.Context)}, nil
		})
	})
}

// overSSH has a connection to address end with ctx if it is one over SSH.
// go-git gives those no context, only the address of a proxy, so this makes
// one that stands for the context.
func overSSH(ctx context.Context, address string) (via transport.ProxyOptions, done func()) {
	ep, err := transport.NewEndpoint(address)
	if err != nil || ep.Protocol != "ssh" {
		return via, func() {}
	}
	id := strconv.FormatUint(sshLinkCount.Add(1), 10)
	sshLinks.Store(id, ctx)
	return transport.ProxyOptions{URL: linkScheme + "://" + id}, func() { sshLinks.Delete(id) }
}

// cutTransport tells a remote where the history in a shallow clone ends. go-git
// does so only to get more or less of it. A remote that is not told takes it
// that whoever has a commit has everything from before it, and leaves out what
// it needs of that.
type cutTransport struct{ transport.Transport }

func (t cutTransport) NewUploadPackSession(at *transport.Endpoint, auth transport.AuthMethod) (transport.UploadPackSession, error) {
	if at.Protocol == "file" {
		shareConsole()
	}
	s, err := t.Transport.NewUploadPackSession(at, auth)
	if err != nil {
		return nil, err
	}
	return &cutSession{UploadPackSession: s}, nil
}

func (t cutTransport) NewReceivePackSession(at *transport.Endpoint, auth transport.AuthMethod) (transport.ReceivePackSession, error) {
	if at.Protocol == "file" {
		shareConsole()
	}
	return t.Transport.NewReceivePackSession(at, auth)
}

type cutSession struct {
	transport.UploadPackSession
	can bool // the remote knows about shallow clones
}

func (s *cutSession) AdvertisedReferencesContext(ctx context.Context) (*packp.AdvRefs, error) {
	refs, err := s.UploadPackSession.AdvertisedReferencesContext(ctx)
	s.can = err == nil && refs.Capabilities.Supports(capability.Shallow)
	return refs, err
}

func (s *cutSession) UploadPack(ctx context.Context, req *packp.UploadPackRequest) (*packp.UploadPackResponse, error) {
	l, _ := ctx.Value(linkKey{}).(*link)
	if l == nil || l.here == nil || len(l.here.cut) == 0 {
		return s.UploadPackSession.UploadPack(ctx, req)
	}
	// go-git asks for all branches of a shallow clone each time.
	req.Wants = slices.DeleteFunc(req.Wants, func(h plumbing.Hash) bool { return l.here.HasEncodedObject(h) == nil })
	if len(req.Wants) > 0 {
		if !s.can {
			return nil, ErrShallow
		}
		if err := req.Capabilities.Set(capability.Shallow); err != nil {
			return nil, err
		}
		req.Shallows = slices.Collect(maps.Keys(l.here.cut))
	}
	return s.UploadPackSession.UploadPack(ctx, req)
}

// linkStorer is a repository for the time a push or a fetch takes. The refs
// are a copy, so nobody else has to wait meanwhile.
type linkStorer struct {
	*filesystem.Storage
	memory.ReferenceStorage
	link *link
	cut  map[plumbing.Hash]bool // the first commits of a shallow clone
}

// EncodedObject is called all the time while a pack is made, when the remote
// has nothing to say. For go-git to follow the history, the first commits of a
// shallow clone have no parents, as for Git: it fails when one is not there. A
// pack is made of the objects of any type, which are as they are.
func (s *linkStorer) EncodedObject(t plumbing.ObjectType, h plumbing.Hash) (plumbing.EncodedObject, error) {
	s.link.alive()
	obj, err := s.Storage.EncodedObject(t, h)
	if err != nil || t != plumbing.CommitObject || !s.cut[h] {
		return obj, err
	}
	var first object.Commit
	if err := first.Decode(obj); err != nil {
		return nil, err
	}
	first.ParentHashes = nil
	is := &orphanCommit{hash: h}
	return is, first.Encode(is)
}

// orphanCommit is a commit without its parents that goes by the name it has with
// them.
type orphanCommit struct {
	plumbing.MemoryObject
	hash plumbing.Hash
}

func (c *orphanCommit) Hash() plumbing.Hash { return c.hash }

// Config has go-git not look for files that are alike. It would do that for
// photos and other large files, too, where it takes minutes and finds nothing,
// and all that time the remote hears nothing.
func (s *linkStorer) Config() (*config.Config, error) {
	cfg, err := s.Storage.Config()
	if err == nil {
		cfg.Pack.Window = 0
	}
	return cfg, err
}

func (s *linkStorer) DeltaObject(t plumbing.ObjectType, h plumbing.Hash) (plumbing.EncodedObject, error) {
	s.link.alive()
	return s.Storage.DeltaObject(t, h)
}

// linkFiles is the folder of a linkStorer. A remote in a folder only shows in
// what is written here that it still sends something.
type linkFiles struct {
	billy.Filesystem
	link *link
	temp []billy.File // and the same files open for reading
}

type linkFile struct {
	billy.File
	link *link
}

func (f linkFile) Write(p []byte) (int, error) {
	f.link.alive()
	return f.File.Write(p)
}

func (d *linkFiles) TempFile(dir, prefix string) (billy.File, error) {
	f, err := d.Filesystem.TempFile(dir, prefix)
	if err != nil {
		return nil, err
	}
	d.temp = append(d.temp, f)
	return linkFile{f, d.link}, nil
}

func (d *linkFiles) Open(name string) (billy.File, error) {
	f, err := d.Filesystem.Open(name)
	if err == nil && slices.ContainsFunc(d.temp, func(t billy.File) bool { return t.Name() == name }) {
		d.temp = append(d.temp, f)
	}
	return f, err
}

// clean removes what is left of a pack that did not come in as a whole. go-git
// forgets it.
func (d *linkFiles) clean() {
	for _, f := range d.temp {
		_ = f.Close()
	}
	for _, f := range d.temp {
		_ = d.Remove(f.Name())
	}
}

// exchange runs work with the remote called name. What it does to refs goes
// into the repository afterwards, except where somebody else has heard from
// the remote in between.
func exchange(ctx context.Context, root, name string, work func(ctx context.Context, remote *git.Remote, refs memory.ReferenceStorage) error) error {
	installTransports()
	unlock := lockRepo(root)
	repo, err := openRepo(root)
	var remote *git.Remote
	if err == nil {
		remote, err = findRemote(repo, name)
	}
	before := memory.ReferenceStorage{}
	if err == nil {
		err = copyRefs(repo, before)
	}
	cut := map[plumbing.Hash]bool{}
	if err == nil {
		var ends []plumbing.Hash
		ends, err = repo.Storer.Shallow()
		for _, h := range ends {
			cut[h] = true
		}
	}
	unlock()
	if err != nil {
		return err
	}
	refs := maps.Clone(before)
	if err := overLink(ctx, func(ctx context.Context, l *link) error {
		files := &linkFiles{Filesystem: repo.Storer.(*filesystem.Storage).Filesystem(), link: l}
		defer files.clean()
		l.here = &linkStorer{filesystem.NewStorage(files, cache.NewObjectLRUDefault()), refs, l, cut}
		return work(ctx, git.NewRemote(l.here, remote.Config()), refs)
	}); err != nil {
		return err
	}
	defer lockRepo(root)()
	still := func(name plumbing.ReferenceName) bool {
		was, known := before[name]
		now, err := repo.Storer.Reference(name)
		return known == (err == nil) && (!known || *was == *now)
	}
	for name, ref := range before {
		if refs[name] == nil && ref.Type() == plumbing.HashReference && still(name) {
			if err := forgetRef(root, repo, name); err != nil {
				return err
			}
		}
	}
	for name, ref := range refs {
		// No branch has a name that this system cannot hold. One of the remote
		// must not keep the others from coming.
		if was := before[name]; was != nil && *was == *ref || !still(name) || !systemHolds(string(name)) {
			continue
		}
		if err := repo.Storer.SetReference(ref); err != nil {
			return err
		}
	}
	return nil
}

// forgetRef removes a ref with the folders only it was in. A branch can have
// the name of one later.
func forgetRef(root string, repo *git.Repository, name plumbing.ReferenceName) error {
	if err := repo.Storer.RemoveReference(name); err != nil {
		return err
	}
	for in := path.Dir(string(name)); strings.Count(in, "/") > 2; in = path.Dir(in) {
		if os.Remove(filepath.Join(commonDir(root), filepath.FromSlash(in))) != nil {
			break
		}
	}
	return nil
}

// forgetGone removes from refs the branches of the remote for which gone is
// true.
func forgetGone(refs memory.ReferenceStorage, remote string, gone func(branch string) bool) {
	for name, ref := range refs {
		branch, is := strings.CutPrefix(string(name), "refs/remotes/"+remote+"/")
		if is && ref.Type() == plumbing.HashReference && gone(branch) {
			delete(refs, name)
		}
	}
}

func copyRefs(repo *git.Repository, to memory.ReferenceStorage) error {
	refs, err := repo.Storer.IterReferences()
	if err != nil {
		return err
	}
	return refs.ForEach(to.SetReference)
}
