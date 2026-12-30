package usage

import (
	"bufio"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"runtime"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/yetone/magpie/internal/sessions"
)

// A change to the shared encoding affects both indexes. A change to
// how one source builds rows only affects that source (#2278).
const packedRowsVersion = "rows-v1"

func appendDiskString(b []byte, s string) []byte {
	b = binary.AppendUvarint(b, uint64(len(s)))
	return append(b, s...)
}

// The path is followed by three 64-bit source fields and two 32-bit
// lengths. Either index can locate the archive without decoding the
// variable-length details. Each entry is limited to 256 MiB.
const rowHeaderSize = 3*8 + 2*4

// diskEntry is c as an entry, appended to b[:0], or nil when it can't be
// kept: a chunk of another computer's day, or one whose times are in a
// zone that can't be named again. A write hands each entry the last one's
// b: grown from nil an entry at a time, a first write of 15.7k sessions
// allocated ~300 MB in the seconds after a cold start's first page, and
// the heap grew to 764 MB before a collection, the footprint's peak
// (#2278).
func diskEntry(b []byte, c *rowChunk) []byte {
	if c.Computer != "" {
		return nil
	}
	archive, locations := c.Archive, c.Locations
	if len(archive) == 0 {
		archive, locations = c.encode(func([]byte) bool { return true })
	}
	b = appendDiskString(b[:0], c.Source.Path)
	start := len(b)
	b = append(b, make([]byte, rowHeaderSize)...)
	put := func(v uint64) { b = binary.AppendUvarint(b, v) }
	put(uint64(c.Count))
	put(uint64(len(locations)))
	for _, loc := range locations {
		name, offset := time.Unix(0, 0).In(loc).Zone()
		if loc == time.Local {
			name = "Local"
		} else if loc != time.UTC && loc.String() != name {
			// a zone of the tz database, named by it
			name = "@" + loc.String()
		}
		b = appendDiskString(b, name)
		put(uint64(int64(offset)))
	}
	put(uint64(c.codexActors.len()))
	for i := range c.codexActors.len() {
		b = appendDiskString(b, c.codexActors.at(i))
	}
	h := b[start : start+rowHeaderSize]
	k := knownOf(c)
	binary.LittleEndian.PutUint64(h, uint64(k.size))
	binary.LittleEndian.PutUint64(h[8:], uint64(k.modified))
	binary.LittleEndian.PutUint64(h[16:], uint64(k.latest))
	binary.LittleEndian.PutUint32(h[24:], uint32(len(b)-start-rowHeaderSize))
	binary.LittleEndian.PutUint32(h[28:], uint32(len(archive)))
	if !readMapped(c.mapped, func() { b = append(b, archive...) }) {
		return nil
	}
	return b
}

var errDiskEntry = errors.New("bad row entry")

// sourceKnown records the (size, modified) fingerprint and latest row
// timestamp of a cached chunk so since-filtered reads can prune unchanged old
// files accurately even when ModTime stayed behind on Windows NTFS.
type sourceKnown struct {
	size, modified, latest int64
}

func (k sourceKnown) matches(s sessions.CallSource) bool {
	return k.size == s.Size && k.modified == s.Modified.UnixNano()
}

func knownOf(c *rowChunk) sourceKnown {
	// The zero time has a nonzero UnixNano. Empty chunks have no last call (#2278).
	var latest int64
	if !c.Latest.IsZero() {
		latest = c.Latest.UnixNano()
	}
	return sourceKnown{size: c.Source.Size, modified: c.Source.Modified.UnixNano(), latest: latest}
}

// A nil reader marks a truncated field. Valid slices, including empty
// strings, still point into the input.
type diskReader []byte

func (r *diskReader) number() uint64 {
	b := *r
	if len(b) != 0 && b[0] < 0x80 {
		*r = b[1:]
		return uint64(b[0])
	}
	n, k := binary.Uvarint(b)
	if k <= 0 {
		*r = nil
		return 0
	}
	*r = b[k:]
	return n
}

func (r *diskReader) field() []byte {
	n := r.number()
	b := *r
	if n > uint64(len(b)) {
		*r = nil
		return nil
	}
	*r = b[n:]
	return b[:n:n]
}

// diskChunk borrows one mapped entry. An invalid entry has a nil archive.
// Check the source before allocating strings, actors or time zones (#2278).
type diskChunk struct {
	sourceKnown
	path    []byte
	details diskReader
	archive []byte
}

func openDiskChunk(b diskReader) diskChunk {
	path := b.field()
	if len(b) < rowHeaderSize {
		return diskChunk{}
	}
	h, rest := b[:rowHeaderSize], b[rowHeaderSize:]
	n := binary.LittleEndian.Uint32(h[24:])
	m := binary.LittleEndian.Uint32(h[28:])
	if n == 0 || m == 0 || uint64(n)+uint64(m) != uint64(len(rest)) {
		return diskChunk{}
	}
	return diskChunk{
		path: path, details: rest[:n:n], archive: rest[n:],
		sourceKnown: sourceKnown{
			size:     int64(binary.LittleEndian.Uint64(h)),
			modified: int64(binary.LittleEndian.Uint64(h[8:])),
			latest:   int64(binary.LittleEndian.Uint64(h[16:])),
		},
	}
}

// A session gets its current source from the caller that requested it.
// Gateway blocks have no session file. Neither needs a stored key or agent.
func (d diskChunk) read() (*rowChunk, error) {
	b := d.details
	c := &rowChunk{Count: int(b.number()), Archive: d.archive}
	if d.latest != 0 {
		c.Latest = time.Unix(0, d.latest).In(time.Local)
	}
	for range b.number() {
		name := b.field()
		offset := int(int64(b.number()))
		if b == nil {
			return nil, errDiskEntry
		}
		var loc *time.Location
		switch {
		case string(name) == "Local":
			loc = time.Local
		case string(name) == "UTC":
			loc = time.UTC
		case len(name) > 0 && name[0] == '@':
			l, err := time.LoadLocation(string(name[1:]))
			if err != nil {
				return nil, err
			}
			loc = l
		default:
			loc = time.FixedZone(string(name), offset)
		}
		c.Locations = append(c.Locations, loc)
	}
	for range b.number() {
		actor := b.field()
		if b == nil {
			return nil, errDiskEntry
		}
		c.codexActors.add(string(actor))
	}
	if b == nil || len(b) != 0 {
		return nil, errDiskEntry
	}
	c.Bytes = int64(len(c.Archive)+len(c.Locations)*8) + c.codexActors.bytes()
	return c, nil
}

// cutDiskEntry is nextDiskEntry of b, and what follows it. The entry can't
// be appended to in place: b may be a read-only mapping.
func cutDiskEntry(b []byte) (entry, rest []byte, ok bool) {
	n, k := binary.Uvarint(b)
	if k <= 0 || n == 0 || n > 256<<20 || uint64(len(b)-k) < 4+n {
		return nil, nil, false
	}
	sum := binary.LittleEndian.Uint32(b[k:])
	end := k + 4 + int(n)
	entry = b[k+4 : end : end]
	if crc32.ChecksumIEEE(entry) != sum {
		return nil, nil, false
	}
	return entry, b[end:], true
}

func nextDiskEntry(r *bufio.Reader) ([]byte, bool) {
	n, err := binary.ReadUvarint(r)
	if err != nil || n == 0 || n > 256<<20 {
		return nil, false
	}
	var sum [4]byte
	if _, err := io.ReadFull(r, sum[:]); err != nil {
		return nil, false
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil || crc32.ChecksumIEEE(b) != binary.LittleEndian.Uint32(sum[:]) {
		return nil, false
	}
	return b, true
}

func writeDiskEntry(w *bufio.Writer, b []byte) error {
	var head [binary.MaxVarintLen64 + 4]byte
	n := binary.PutUvarint(head[:], uint64(len(b)))
	binary.LittleEndian.PutUint32(head[n:], crc32.ChecksumIEEE(b))
	if _, err := w.Write(head[:n+4]); err != nil {
		return err
	}
	_, err := w.Write(b)
	return err
}

// diskMapping is the file mapped into memory, where the system can map
// it: the chunks read from it are of its pages, not of the heap. Their
// 41MB of a 421k-call history were a fifth of a warm magpie's heap, and
// the collector let the heap grow by as much again before collecting
// (#3493). It is unmapped once no chunk read from it is left.
type diskMapping struct {
	data []byte
	// spill: a build's own file (archiveSpill), not requests-v1.bin
	spill bool
}

// diskUnmapped, in tests, is told each time a mapping is let go of.
var diskUnmapped atomic.Pointer[func()]

// readMapped runs fn, which reads m's pages (none, with m nil). A fault
// reading them, the file cut short under the mapping by another program,
// is false and not a crash: magpie only ever renames a new file over it.
func readMapped(m *diskMapping, fn func()) (ok bool) {
	if m == nil {
		fn()
		return true
	}
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
	defer func() {
		if r := recover(); r != nil {
			if _, fault := r.(runtime.Error); !fault {
				panic(r)
			}
			ok = false
		}
	}()
	fn()
	runtime.KeepAlive(m)
	return true
}
