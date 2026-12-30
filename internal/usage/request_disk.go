package usage

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"

	"github.com/yetone/magpie/internal/sessions"
)

const requestRowsVersion = "magpie-requests-v2"

var requestDiskKey = requestRowsVersion + "\n" + packedRowsVersion + "\n" + sessions.CallCacheVersion()

func requestDiskPath() string {
	return filepath.Join(filepath.Dir(sessions.CachePath()), "requests-v1.bin")
}

// requestDiskLeast is how many session files must want reading before the
// file is read for them: a page after a call reads one or two again.
var requestDiskLeast = 64

// diskHeader is the file's first entry.
func diskHeader(key, root, meta string) []byte {
	var b []byte
	for _, s := range []string{key, root, meta} {
		b = appendDiskString(b, s)
	}
	return b
}

// readDiskEntries hands each entry of the file at path to each in turn,
// for this version, root and meta. raw is the entry's bytes,
// whole, to be written on as they are; with m, they are of m's pages,
// read-only, and good while m is.
func readDiskEntries(path, root, meta string, each func(raw []byte, m *diskMapping) bool) {
	want := diskHeader(requestDiskKey, root, meta)
	if m, ok := mapDiskFile(path); ok {
		readMapped(m, func() {
			header, b, ok := cutDiskEntry(m.data)
			if !ok || !bytes.Equal(header, want) {
				return
			}
			for {
				var raw []byte
				if raw, b, ok = cutDiskEntry(b); !ok || !each(raw, m) {
					return
				}
			}
		})
		m.read()
		return
	}
	in, err := os.Open(path)
	if err != nil {
		return
	}
	defer in.Close()
	r := bufio.NewReaderSize(in, 1<<20)
	header, ok := nextDiskEntry(r)
	if !ok || !bytes.Equal(header, want) {
		return
	}
	for {
		raw, ok := nextDiskEntry(r)
		if !ok || !each(raw, nil) {
			return
		}
	}
}

// fromDisk puts in idx the chunks the file holds of the sources in want,
// each still the size and mtime it was. idx is a private copy (private).
func (idx *requestIndex) fromDisk(want map[string]sessions.CallSource) {
	readDiskEntries(requestDiskPath(), idx.root, idx.meta, func(raw []byte, m *diskMapping) bool {
		d := openDiskChunk(raw)
		if d.archive == nil {
			return false
		}
		s, ok := want[string(d.path)]
		if !ok || !d.matches(s) {
			return true
		}
		c, err := d.read()
		if err != nil {
			return false
		}
		c.Source, c.mapped = s, m
		c.serial = sourceSerial(idx.root, idx.meta, s)
		c.used = useAt(idx.tick)
		idx.chunks[s.Path] = c
		return true
	})
}

// toDisk writes chunks, and the entries of the file before it for the
// paths in on that chunks doesn't hold, as the file for root and meta.
func toDisk(root, meta string, chunks map[string]*rowChunk, on map[string]bool) error {
	saveAsks() // the asks its rows were made of first (catalogBase)
	path := requestDiskPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	out, err := os.CreateTemp(filepath.Dir(path), "requests-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	w := bufio.NewWriterSize(out, 1<<20)
	err = writeDiskEntry(w, diskHeader(requestDiskKey, root, meta))
	var buf []byte
	for _, c := range chunks {
		if err != nil {
			break
		}
		if b := diskEntry(buf, c); b != nil {
			err = writeDiskEntry(w, b)
			buf = b
		}
	}
	if err == nil {
		readDiskEntries(path, root, meta, func(raw []byte, _ *diskMapping) bool {
			d := openDiskChunk(raw)
			if d.archive == nil {
				return false
			}
			if on[string(d.path)] && chunks[string(d.path)] == nil {
				err = writeDiskEntry(w, raw)
			}
			return err == nil
		})
	}
	if err == nil {
		err = w.Flush()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(out.Name(), path)
}

// onDisk is a copy of each chunk of chunks whose Archive is of the heap
// or a build's spill, with the same Archive of the pages of the file toDisk just wrote; save
// swaps them in for the chunks of the same serial. Made
// in this run, they held a cold build's archives on the heap until the
// next start: 32MB of 15.7k sessions, and a resting heap 40MB over a warm
// start's (#3493). Nothing on a system that maps no file.
func onDisk(root, meta string, chunks map[string]*rowChunk) map[string]*rowChunk {
	kept := map[string]*rowChunk{}
	readDiskEntries(requestDiskPath(), root, meta, func(raw []byte, m *diskMapping) bool {
		if m == nil {
			return false
		}
		d := openDiskChunk(raw)
		if d.archive == nil {
			return false
		}
		c := chunks[string(d.path)]
		if c == nil || c.serial == 0 || c.pagesRank() == 2 || len(c.Archive) == 0 {
			return true
		}
		if !d.matches(c.Source) || !bytes.Equal(d.archive, c.Archive) {
			return true
		}
		next := *c
		next.Archive, next.mapped = d.archive, m
		kept[c.Source.Path] = &next
		return true
	})
	return kept
}

// readDiskKnown reads the (size, modified, latest) prefix of every entry in
// requests-v1.bin matching root and meta without decoding archives.
func readDiskKnown(root, meta string) map[string]sourceKnown {
	var known map[string]sourceKnown
	readDiskEntries(requestDiskPath(), root, meta, func(raw []byte, _ *diskMapping) bool {
		d := openDiskChunk(raw)
		if d.archive == nil {
			return false
		}
		if known == nil {
			known = map[string]sourceKnown{}
		}
		known[string(d.path)] = d.sourceKnown
		return true
	})
	return known
}
