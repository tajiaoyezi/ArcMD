package search

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const (
	cacheMagic          = "ARCMSCH\x01"
	cacheVersion uint32 = 5
	cacheHeadLen        = len(cacheMagic) + 4 + 8 + 4 // magic(8) + ver(4) + gen(8) + count(4)
	cacheMinRec         = 4*4 + 4*4 + 20 + 4          // 4 strs + 4 collection counts + size/mod + textLen
)

// inlineTextBudget caps how many bytes of extracted document text an Index
// keeps directly in RAM when backed by a disk cache file. Workspaces above this
// budget keep metadata, icons, links, and tags in RAM and stream document text
// on demand from search-cache.bin.
var inlineTextBudget int64 = 4 << 20

var (
	errInvalidCache = errors.New("search: invalid or incompatible disk cache")
	cacheGenSeq     atomic.Uint64
	cacheLocks      sync.Map // clean path -> *sync.RWMutex
)

func nextCacheGen() uint64 {
	n := cacheGenSeq.Add(1)
	now := uint64(time.Now().UnixNano())
	gen := (now << 16) ^ n
	if gen == 0 {
		gen = 1
	}
	return gen
}

func cacheLockFor(path string) *sync.RWMutex {
	clean := filepath.Clean(path)
	if v, ok := cacheLocks.Load(clean); ok {
		return v.(*sync.RWMutex)
	}
	mu := &sync.RWMutex{}
	actual, _ := cacheLocks.LoadOrStore(clean, mu)
	return actual.(*sync.RWMutex)
}

type cacheReader struct {
	mu   *sync.RWMutex
	f    *os.File
	size int64
	gen  uint64
	buf  []byte
}

// openCacheReader opens path under its read lock and verifies that its header
// matches wantGen (when wantGen != 0). Callers must invoke close() before
// returning or taking a write lock on the same path.
func openCacheReader(path string, wantGen uint64) *cacheReader {
	if path == "" {
		return nil
	}
	mu := cacheLockFor(path)
	mu.RLock()
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() < int64(cacheHeadLen) {
		mu.RUnlock()
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		mu.RUnlock()
		return nil
	}
	var head [cacheHeadLen]byte
	if _, err := io.ReadFull(f, head[:]); err != nil {
		_ = f.Close()
		mu.RUnlock()
		return nil
	}
	if string(head[:len(cacheMagic)]) != cacheMagic ||
		binary.LittleEndian.Uint32(head[len(cacheMagic):]) != cacheVersion {
		_ = f.Close()
		mu.RUnlock()
		return nil
	}
	gen := binary.LittleEndian.Uint64(head[len(cacheMagic)+4:])
	if wantGen != 0 && gen != wantGen {
		_ = f.Close()
		mu.RUnlock()
		return nil
	}
	return &cacheReader{mu: mu, f: f, size: info.Size(), gen: gen}
}

func (cr *cacheReader) close() {
	if cr == nil {
		return
	}
	if cr.f != nil {
		_ = cr.f.Close()
		cr.f = nil
	}
	if cr.mu != nil {
		cr.mu.RUnlock()
		cr.mu = nil
	}
	cr.buf = nil
}

const maxReaderReuseBuf = 256 << 10

// readBytes reads n bytes at off into a reusable buffer (valid until the next
// readBytes call on cr). Returns ok=false on EOF/corruption/bounds errors.
func (cr *cacheReader) readBytes(off int64, n uint32) ([]byte, bool) {
	if n == 0 {
		return nil, true
	}
	if cr == nil || cr.f == nil || off < int64(cacheHeadLen) || off+int64(n) > cr.size {
		return nil, false
	}
	length := int(n)
	var dst []byte
	if length <= maxReaderReuseBuf {
		if cap(cr.buf) < length {
			cr.buf = make([]byte, length)
		}
		dst = cr.buf[:length]
	} else {
		dst = make([]byte, length)
	}
	if _, err := cr.f.ReadAt(dst, off); err != nil {
		return nil, false
	}
	return dst, true
}

func (cr *cacheReader) readString(off int64, n uint32) (string, bool) {
	b, ok := cr.readBytes(off, n)
	if !ok || len(b) == 0 {
		return "", ok
	}
	return string(b), true
}

type cacheWriter struct {
	dstPath string
	tmpPath string
	f       *os.File
	w       *bufio.Writer
	gen     uint64
	pos     int64
	scratch [8]byte
	copyBuf []byte
	closed  bool
}

func newCacheWriter(path string) (*cacheWriter, error) {
	if path == "" {
		return nil, errors.New("search: empty cache path")
	}
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("search: cache target is not a regular file")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return nil, err
	}
	cw := &cacheWriter{
		dstPath: path,
		tmpPath: f.Name(),
		f:       f,
		w:       bufio.NewWriterSize(f, 256<<10),
		gen:     nextCacheGen(),
	}
	if _, err := cw.writeRawString(cacheMagic); err != nil {
		cw.abort()
		return nil, err
	}
	if err := cw.writeU32(cacheVersion); err != nil {
		cw.abort()
		return nil, err
	}
	if err := cw.writeU64(cw.gen); err != nil {
		cw.abort()
		return nil, err
	}
	if err := cw.writeU32(0); err != nil { // patched with final count in commit
		cw.abort()
		return nil, err
	}
	return cw, nil
}

func (cw *cacheWriter) abort() {
	if cw == nil || cw.closed {
		return
	}
	cw.closed = true
	if cw.f != nil {
		_ = cw.f.Close()
		cw.f = nil
	}
	if cw.tmpPath != "" {
		_ = os.Remove(cw.tmpPath)
	}
}

func (cw *cacheWriter) writeRawString(s string) (int, error) {
	n, err := cw.w.WriteString(s)
	cw.pos += int64(n)
	return n, err
}

func (cw *cacheWriter) writeBytes(b []byte) error {
	n, err := cw.w.Write(b)
	cw.pos += int64(n)
	return err
}

func (cw *cacheWriter) writeU32(v uint32) error {
	binary.LittleEndian.PutUint32(cw.scratch[:4], v)
	return cw.writeBytes(cw.scratch[:4])
}

func (cw *cacheWriter) writeU64(v uint64) error {
	binary.LittleEndian.PutUint64(cw.scratch[:], v)
	return cw.writeBytes(cw.scratch[:])
}

func (cw *cacheWriter) writeStr(s string) error {
	if uint64(len(s)) > uint64(^uint32(0)) {
		return errors.New("search: cache string too large")
	}
	if err := cw.writeU32(uint32(len(s))); err != nil {
		return err
	}
	_, err := cw.writeRawString(s)
	return err
}

func (cw *cacheWriter) writeStrSlice(items []string) error {
	if uint64(len(items)) > uint64(^uint32(0)) {
		return errors.New("search: cache slice too large")
	}
	if err := cw.writeU32(uint32(len(items))); err != nil {
		return err
	}
	for _, s := range items {
		if err := cw.writeStr(s); err != nil {
			return err
		}
	}
	return nil
}

func (cw *cacheWriter) writeSpanSlice(spans [][2]int) error {
	if uint64(len(spans)) > uint64(^uint32(0)) {
		return errors.New("search: cache spans too large")
	}
	if err := cw.writeU32(uint32(len(spans))); err != nil {
		return err
	}
	for _, sp := range spans {
		if sp[0] < 0 || sp[1] < sp[0] || uint64(sp[1]) > uint64(^uint32(0)) {
			return errors.New("search: invalid span in cache")
		}
		if err := cw.writeU32(uint32(sp[0])); err != nil {
			return err
		}
		if err := cw.writeU32(uint32(sp[1])); err != nil {
			return err
		}
	}
	return nil
}

// writeEntry writes one entry record and returns the byte offset and length of
// its text payload inside the cache file. When e.diskBacked is true, text bytes
// are streamed directly from src without allocating a Go string.
func (cw *cacheWriter) writeEntry(e *entry, text string, src *cacheReader) (textOff int64, textLen uint32, err error) {
	if e == nil {
		for range 8 {
			if err := cw.writeU32(0); err != nil {
				return 0, 0, err
			}
		}
		if err := cw.writeU64(0); err != nil {
			return 0, 0, err
		}
		if err := cw.writeU64(0); err != nil {
			return 0, 0, err
		}
		if err := cw.writeU32(0); err != nil {
			return 0, 0, err
		}
		if err := cw.writeU32(0); err != nil {
			return 0, 0, err
		}
		return cw.pos, 0, nil
	}
	for _, s := range []string{e.space, e.path, e.file, e.icon} {
		if err := cw.writeStr(s); err != nil {
			return 0, 0, err
		}
	}
	links, tags := e.links, e.tags
	if !e.metaReady && !e.diskBacked {
		links, tags = extractEntryMeta(text, e.codeSpans)
	}
	if err := cw.writeStrSlice(links); err != nil {
		return 0, 0, err
	}
	if err := cw.writeStrSlice(tags); err != nil {
		return 0, 0, err
	}
	if err := cw.writeSpanSlice(e.codeSpans); err != nil {
		return 0, 0, err
	}
	if err := cw.writeU32(uint32(len(e.fileLinks))); err != nil {
		return 0, 0, err
	}
	for _, link := range e.fileLinks {
		if err := cw.writeStr(link.Path); err != nil {
			return 0, 0, err
		}
		if err := cw.writeU32(uint32(link.Start)); err != nil {
			return 0, 0, err
		}
		if err := cw.writeU32(uint32(link.End)); err != nil {
			return 0, 0, err
		}
	}
	if err := cw.writeU64(uint64(e.size)); err != nil {
		return 0, 0, err
	}
	if err := cw.writeU64(uint64(e.mod.Unix())); err != nil {
		return 0, 0, err
	}
	if err := cw.writeU32(uint32(e.mod.Nanosecond())); err != nil {
		return 0, 0, err
	}
	if e.diskBacked {
		if err := cw.writeU32(e.textLen); err != nil {
			return 0, 0, err
		}
		textOff = cw.pos
		textLen = e.textLen
		if e.textLen == 0 {
			return textOff, 0, nil
		}
		if src == nil || src.f == nil || e.textOff < int64(cacheHeadLen) || e.textOff+int64(e.textLen) > src.size {
			return 0, 0, errInvalidCache
		}
		if cw.copyBuf == nil {
			cw.copyBuf = make([]byte, 256<<10)
		}
		rem := int64(e.textLen)
		off := e.textOff
		for rem > 0 {
			chunk := int64(len(cw.copyBuf))
			if rem < chunk {
				chunk = rem
			}
			buf := cw.copyBuf[:chunk]
			if _, err := src.f.ReadAt(buf, off); err != nil {
				return 0, 0, err
			}
			if err := cw.writeBytes(buf); err != nil {
				return 0, 0, err
			}
			off += chunk
			rem -= chunk
		}
		return textOff, textLen, nil
	}
	if uint64(len(text)) > uint64(^uint32(0)) {
		return 0, 0, errors.New("search: cache string too large")
	}
	textLen = uint32(len(text))
	if err := cw.writeU32(textLen); err != nil {
		return 0, 0, err
	}
	textOff = cw.pos
	if _, err := cw.writeRawString(text); err != nil {
		return 0, 0, err
	}
	return textOff, textLen, nil
}

// commit finalizes the temp file and atomically renames it over dstPath.
// Any cacheReader on dstPath MUST be closed before calling commit to prevent
// deadlocks and Windows rename conflicts.
func (cw *cacheWriter) commit(count uint32) error {
	if cw == nil || cw.closed {
		return errors.New("search: cache writer closed")
	}
	if err := cw.w.Flush(); err != nil {
		cw.abort()
		return err
	}
	if _, err := cw.f.Seek(int64(len(cacheMagic)+4+8), io.SeekStart); err != nil {
		cw.abort()
		return err
	}
	binary.LittleEndian.PutUint32(cw.scratch[:4], count)
	if _, err := cw.f.Write(cw.scratch[:4]); err != nil {
		cw.abort()
		return err
	}
	if err := cw.f.Sync(); err != nil {
		cw.abort()
		return err
	}
	if err := cw.f.Close(); err != nil {
		cw.f = nil
		cw.abort()
		return err
	}
	cw.f = nil
	cw.closed = true
	if err := os.Chmod(cw.tmpPath, 0o600); err != nil {
		_ = os.Remove(cw.tmpPath)
		return err
	}
	mu := cacheLockFor(cw.dstPath)
	mu.Lock()
	err := os.Rename(cw.tmpPath, cw.dstPath)
	mu.Unlock()
	if err != nil {
		_ = os.Remove(cw.tmpPath)
		return err
	}
	return nil
}

// SaveCache atomically writes the pure disk index snapshot to path with 0600
// permissions so private document text stays unreadable to other local users.
// Live unsaved overlays must never be passed to SaveCache.
func SaveCache(path string, ix *Index) error {
	if path == "" {
		return nil
	}
	cw, err := newCacheWriter(path)
	if err != nil {
		return err
	}
	var src *cacheReader
	if ix != nil && ix.cachePath != "" {
		src = openCacheReader(ix.cachePath, ix.cacheGen)
	}
	var count uint32
	if ix != nil {
		count = uint32(len(ix.order))
		for _, k := range ix.order {
			e := ix.entries[k]
			var txt string
			if e != nil {
				txt = e.text
			}
			if _, _, err := cw.writeEntry(e, txt, src); err != nil {
				src.close()
				cw.abort()
				return err
			}
		}
	}
	src.close()
	return cw.commit(count)
}

// LoadCache reads a previously saved disk index snapshot. Corrupt, symlinked,
// missing, or incompatible caches return an error so callers rebuild safely.
// For caches exceeding inlineTextBudget, extracted text stays on disk and is
// streamed on demand so large workspaces keep only compact metadata in RAM.
func LoadCache(path string) (*Index, error) {
	if path == "" {
		return nil, errInvalidCache
	}
	mu := cacheLockFor(path)
	mu.RLock()
	defer mu.RUnlock()

	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errInvalidCache
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	r := bufio.NewReaderSize(f, 256<<10)
	read := int64(0)
	size := info.Size()
	readInto := func(dst []byte) bool {
		if int64(len(dst)) > size-read {
			return false
		}
		if _, err := io.ReadFull(r, dst); err != nil {
			return false
		}
		read += int64(len(dst))
		return true
	}
	skipBytes := func(n int64) bool {
		if n < 0 || n > size-read {
			return false
		}
		if n == 0 {
			return true
		}
		if int64(r.Buffered()) >= n {
			if _, err := r.Discard(int(n)); err != nil {
				return false
			}
			read += n
			return true
		}
		read += n
		if _, err := f.Seek(read, io.SeekStart); err != nil {
			return false
		}
		r.Reset(f)
		return true
	}

	if size < int64(cacheHeadLen) {
		return nil, errInvalidCache
	}
	var head [cacheHeadLen]byte
	if !readInto(head[:]) || string(head[:len(cacheMagic)]) != cacheMagic {
		return nil, errInvalidCache
	}
	ver := binary.LittleEndian.Uint32(head[len(cacheMagic):])
	if ver != cacheVersion {
		return nil, errInvalidCache
	}
	gen := binary.LittleEndian.Uint64(head[len(cacheMagic)+4:])
	count := binary.LittleEndian.Uint32(head[len(cacheMagic)+12:])
	if uint64(count)*cacheMinRec > uint64(size-read) {
		return nil, errInvalidCache
	}

	var fixedBuf [20]byte
	const maxReuseBuf = 256 << 10
	var strBuf []byte
	readStr := func() (string, bool) {
		if !readInto(fixedBuf[:4]) {
			return "", false
		}
		n := int(binary.LittleEndian.Uint32(fixedBuf[:4]))
		if n < 0 || int64(n) > size-read {
			return "", false
		}
		if n == 0 {
			return "", true
		}
		var dst []byte
		if n <= maxReuseBuf {
			if cap(strBuf) < n {
				strBuf = make([]byte, n)
			}
			dst = strBuf[:n]
		} else {
			dst = make([]byte, n)
		}
		if !readInto(dst) {
			return "", false
		}
		return string(dst), true
	}
	readStrSlice := func() ([]string, bool) {
		if !readInto(fixedBuf[:4]) {
			return nil, false
		}
		n := binary.LittleEndian.Uint32(fixedBuf[:4])
		if n == 0 {
			return nil, true
		}
		if uint64(n)*4 > uint64(size-read) {
			return nil, false
		}
		out := make([]string, n)
		for i := range out {
			s, ok := readStr()
			if !ok {
				return nil, false
			}
			out[i] = s
		}
		return out, true
	}

	readSpanSlice := func() ([][2]int, bool) {
		if !readInto(fixedBuf[:4]) {
			return nil, false
		}
		n := binary.LittleEndian.Uint32(fixedBuf[:4])
		if n == 0 {
			return nil, true
		}
		if uint64(n)*8 > uint64(size-read) {
			return nil, false
		}
		out := make([][2]int, n)
		for i := range out {
			if !readInto(fixedBuf[:8]) {
				return nil, false
			}
			a := binary.LittleEndian.Uint32(fixedBuf[:4])
			z := binary.LittleEndian.Uint32(fixedBuf[4:8])
			if z < a {
				return nil, false
			}
			out[i] = [2]int{int(a), int(z)}
		}
		return out, true
	}

	diskMode := size > inlineTextBudget
	ix := newIndex(int(count))
	if diskMode {
		ix.cachePath = path
		ix.cacheGen = gen
	}
	for i := uint32(0); i < count; i++ {
		space, ok1 := readStr()
		relPath, ok2 := readStr()
		file, ok3 := readStr()
		icon, ok4 := readStr()
		links, ok5 := readStrSlice()
		tags, ok6 := readStrSlice()
		codeSpans, ok7 := readSpanSlice()
		if !readInto(fixedBuf[:4]) {
			return nil, errInvalidCache
		}
		n := binary.LittleEndian.Uint32(fixedBuf[:4])
		if uint64(n)*12 > uint64(size-read) {
			return nil, errInvalidCache
		}
		var files []FileLink
		for range n {
			dest, ok := readStr()
			if !ok || !readInto(fixedBuf[:8]) {
				return nil, errInvalidCache
			}
			files = append(files, FileLink{Path: dest, Start: int(binary.LittleEndian.Uint32(fixedBuf[:4])), End: int(binary.LittleEndian.Uint32(fixedBuf[4:8]))})
		}
		okMeta := readInto(fixedBuf[:20])
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || !ok7 || !okMeta {
			return nil, errInvalidCache
		}
		entrySize := int64(binary.LittleEndian.Uint64(fixedBuf[:8]))
		modSec := int64(binary.LittleEndian.Uint64(fixedBuf[8:16]))
		modNsec := int32(binary.LittleEndian.Uint32(fixedBuf[16:20]))
		if !readInto(fixedBuf[:4]) {
			return nil, errInvalidCache
		}
		textLen := binary.LittleEndian.Uint32(fixedBuf[:4])
		for _, l := range files {
			if l.Start < 0 || l.End <= l.Start || l.End > int(textLen) {
				return nil, errInvalidCache
			}
		}
		if int64(textLen) > size-read {
			return nil, errInvalidCache
		}
		textOff := read
		var text string
		if diskMode {
			if !skipBytes(int64(textLen)) {
				return nil, errInvalidCache
			}
		} else if textLen > 0 {
			var dst []byte
			if int(textLen) <= maxReuseBuf {
				if cap(strBuf) < int(textLen) {
					strBuf = make([]byte, textLen)
				}
				dst = strBuf[:textLen]
			} else {
				dst = make([]byte, textLen)
			}
			if !readInto(dst) {
				return nil, errInvalidCache
			}
			text = string(dst)
		}
		if space == "" || relPath == "" {
			continue
		}
		k := key{space, relPath}
		if _, dup := ix.entries[k]; dup {
			continue
		}
		e := &entry{
			file:       file,
			text:       text,
			icon:       icon,
			links:      links,
			tags:       tags,
			codeSpans:  codeSpans,
			fileLinks:  files,
			diskBacked: diskMode,
			metaReady:  true,
			textOff:    textOff,
			textLen:    textLen,
			size:       entrySize,
			mod:        time.Unix(modSec, int64(modNsec)),
			space:      space,
			path:       relPath,
		}
		if !diskMode {
			e.textOff = 0
		}
		ix.entries[k] = e
		ix.order = append(ix.order, k)
		ix.totalText += int64(textLen)
	}
	if read != size {
		return nil, errInvalidCache
	}
	return ix, nil
}
