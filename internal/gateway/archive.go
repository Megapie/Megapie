package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yetone/magpie/internal/redact"
)

type archiveWriter interface {
	Put(ctx context.Context, name string, data []byte) error
}

// ArchiveHeader carries a call's archive id on its response.
const ArchiveHeader = "X-Magpie-Archive-Id"

// archiveQueue is how many calls wait for a write at most, and
// archiveQueueBytes how much their bodies come to together. The bodies wait
// in files, closed until their turn, so a call waiting holds its headers
// and up to 32 KB. 16 calls were too few: calls are saved one after
// another, a third of a second for a request of 1 MB, so most of a burst of
// refusals or canceled requests was dropped with a line in the log (cxzlw
// on Discord).
const (
	archiveQueue      = 512
	archiveQueueBytes = 1 << 30
)

const archiveLimit int64 = 32 << 20

var archiveGeneration atomic.Uint64
var archiveWrites sync.Mutex

// wire is what an archived call keeps besides what Call has: the request's
// method, path, headers and whole body, the response's, and where it goes.
type wire struct {
	generation   uint64
	name         string // <date>/<id>
	method, path string
	query        string // its secrets taken out on the way (a key= Gemini's way)
	req          http.Header
	body         []byte // the request's, until it is written to reqFull
	reqFull      *spool
	res          *captureResponseWriter
	to           archiveWriter
}

var localArchiveWriter = func() archiveWriter { return LocalArchive() }

func archiveDest() (archiveWriter, bool) {
	if HidesRequestText() {
		return nil, false
	}
	return localArchiveWriter(), true
}

// archiving is r's wire when the archive is on, nil otherwise: nothing is
// kept, and nothing sent.
func archiving(r *http.Request, res *captureResponseWriter, start time.Time) *wire {
	to, ok := archiveDest()
	if !ok {
		return nil
	}
	name, id := archiveID(start)
	res.Header().Set(ArchiveHeader, id)
	res.full = &spool{limit: archiveLimit}
	return &wire{generation: archiveGeneration.Load(), name: name, method: r.Method, path: r.URL.Path,
		query: r.URL.RawQuery, req: r.Header.Clone(), res: res, to: to}
}

// archiveID is a new call's name in the archive, "<date>/<id>", and its
// id: the date it began, in UTC, and an id of its own.
func archiveID(start time.Time) (name, id string) {
	b := make([]byte, 8)
	rand.Read(b)
	id = start.UTC().Format("150405") + "-" + hex.EncodeToString(b)
	return start.UTC().Format("2006-01-02") + "/" + id, id
}

// archiveName is where the archive keeps c, "<date>/<id>", or "" when it
// isn't kept: what its usage rows carry.
func (c *Call) archiveName() string {
	if c.wire != nil {
		return c.wire.name
	}
	return c.Archive
}

// discardArchive drops what a call's archive kept that never went to the
// queue — a request that ended without being recorded.
func discardArchive(res *captureResponseWriter) {
	if res.full != nil {
		res.full.discard()
	}
}

// ArchiveName is where the archive keeps the call named "<date>/<id>",
// under the archive folder; false for a name not of that shape,
// which is never one magpie made.
func ArchiveName(date, id string) (string, bool) {
	if _, err := time.Parse("2006-01-02", date); err != nil || len(id) == 0 || len(id) > 64 {
		return "", false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c == '-') {
			return "", false
		}
	}
	return "archive/" + date + "/" + id + ".json", true
}

// ArchiveReadMost allows two 32 MiB bodies and their JSON escapes.
const ArchiveReadMost = 80 << 20

var ErrArchiveTooLarge = errors.New("archive is too large to display")

func ReadArchive(body io.Reader, size int64) (Archived, int64, error) {
	if size > ArchiveReadMost {
		return Archived{}, size, ErrArchiveTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(body, ArchiveReadMost+1))
	if err != nil {
		return Archived{}, 0, err
	}
	if len(data) > ArchiveReadMost {
		return Archived{}, -1, ErrArchiveTooLarge
	}
	var a Archived
	err = json.Unmarshal(data, &a)
	return a, int64(len(data)), err
}

// Archived is a call as the archive keeps it.
type Archived struct {
	ID       string      `json:"id"`   // <date>/<id>
	Call     Call        `json:"call"` // as Recent calls has it, its bodies below
	Request  ArchivePart `json:"request"`
	Response ArchivePart `json:"response"`
	// Upstream: each request magpie sent upstream for it, its headers
	// both ways (wire_headers.go), their secrets taken out; none in an
	// archive from before them
	Upstream []UpstreamHeaders `json:"upstream,omitempty"`
	// UpstreamMore: the upstream requests past those, not kept
	UpstreamMore int `json:"upstreamMore,omitempty"`
}

// ArchivePart is one way of a call: the request, or the response.
type ArchivePart struct {
	Method  string              `json:"method,omitempty"`
	Path    string              `json:"path,omitempty"`
	Status  int                 `json:"status,omitempty"`
	Headers map[string][]string `json:"headers"`
	Body    string              `json:"body"`
	// Size is the whole body's, in bytes, as the gateway had it, before
	// its secrets were taken out; none in an archive from before #447
	Size      int64 `json:"size,omitempty"`
	Truncated bool  `json:"truncated,omitempty"`
}

type archiveJob struct {
	c        Call
	w        *wire
	resHead  http.Header
	req, res *spool
}

var (
	// archiveQ guards the queue: the calls waiting, oldest first, the
	// bytes of their bodies, the call being saved ("" when none is, and
	// no goroutine runs), and what became of the last ones not kept
	archiveQ     sync.Mutex
	archiveJobs  []archiveJob
	archiveBytes int64
	archiveNow   string
	archiveLost  []lostArchive
	// archivePending counts the writes queued and under way, for a test
	// to wait for
	archivePending sync.WaitGroup
	archiveMu      sync.Mutex
	archiveErr     string // the last write's failure, "" once one succeeds
	archiveErrAt   time.Time
)

// archive queues c's write; c.wire is set.
func archive(c Call) {
	w := c.wire
	// the response's file is the job's now, and the request's body goes
	// to one, so nothing whole is held while the call waits
	req := &spool{limit: archiveLimit}
	req.add(w.body)
	w.body = nil
	res := w.res.full
	w.res.full = nil
	if res == nil {
		res = &spool{}
	}
	queueArchive(archiveJob{c: c, w: w, resHead: w.res.Header().Clone(), req: req, res: res})
}

// lostArchive is a call the archive was to keep and doesn't.
type lostArchive struct {
	name    string
	dropped bool // the queue was full; else its write failed
}

// archiveLostKept is how many of the last calls not kept are remembered,
// for the page to say why.
const archiveLostKept = 512

// bytes is what j's bodies take on the disk while it waits.
func (j *archiveJob) bytes() int64 { return j.req.kept + j.res.kept }

// queueArchive puts j in the write queue, or drops it when the queue is
// full.
func queueArchive(j archiveJob) {
	n := j.bytes()
	j.req.park()
	j.res.park()
	archiveQ.Lock()
	waiting, held := len(archiveJobs), archiveBytes
	if full := waiting >= archiveQueue || waiting > 0 && held+n > archiveQueueBytes; full {
		loseArchive(j.w.name, true)
		archiveQ.Unlock()
		j.req.discard()
		j.res.discard()
		log.Printf("request archive: %s dropped: %d calls (%d MB) already waiting to be saved", j.w.name, waiting, held>>20)
		return
	}
	archivePending.Add(1)
	archiveJobs = append(archiveJobs, j)
	archiveBytes += n
	idle := archiveNow == ""
	if idle {
		archiveNow = j.w.name
	}
	archiveQ.Unlock()
	if idle {
		go saveQueuedArchives()
	}
}

// saveQueuedArchives saves the calls waiting, one after another, until none is.
func saveQueuedArchives() {
	for {
		archiveQ.Lock()
		if len(archiveJobs) == 0 {
			archiveJobs, archiveNow = nil, ""
			archiveQ.Unlock()
			return
		}
		j := archiveJobs[0]
		archiveJobs[0] = archiveJob{}
		archiveJobs = archiveJobs[1:]
		archiveBytes -= j.bytes()
		archiveNow = j.w.name
		archiveQ.Unlock()
		saveArchive(j)
		archivePending.Done()
	}
}

// loseArchive remembers that name isn't kept; archiveQ is held.
func loseArchive(name string, dropped bool) {
	if len(archiveLost) >= archiveLostKept {
		archiveLost = append(archiveLost[:0], archiveLost[1:]...)
	}
	archiveLost = append(archiveLost, lostArchive{name, dropped})
}

// ArchiveMissing says why the call "<date>/<id>" isn't in the archive, as
// far as this run of magpie knows: it still waits to be saved, it was
// dropped because too many did, or saving it failed. None of them: it was
// removed for the archive's size, or an earlier run lost it.
func ArchiveMissing(name string) (waiting, dropped, failed bool) {
	archiveQ.Lock()
	defer archiveQ.Unlock()
	if name == archiveNow {
		return true, false, false
	}
	for i := range archiveJobs {
		if archiveJobs[i].w.name == name {
			return true, false, false
		}
	}
	for _, l := range archiveLost {
		if l.name == name {
			return false, l.dropped, !l.dropped
		}
	}
	return false, false, false
}

func saveArchive(j archiveJob) {
	defer j.req.discard()
	defer j.res.discard()
	if j.w.generation != archiveGeneration.Load() {
		return
	}
	c := j.c
	c.wire = nil
	c.RequestBody, c.ResponseBody = "", ""
	reqBody, err1 := j.req.read()
	resBody, err2 := j.res.read()
	if err := errors.Join(err1, err2); err != nil {
		archiveFailed(j.w.name, err)
		return
	}
	c.Error, c.Fallback = redact.Scrub(c.Error), redact.Scrub(c.Fallback)
	path := j.w.path
	if j.w.query != "" {
		path += "?" + scrubQuery(j.w.query)
	}
	a := Archived{ID: j.w.name, Call: c,
		Request: ArchivePart{Method: j.w.method, Path: path, Headers: scrubHeaders(j.w.req),
			Body: string(redact.ScrubJSON(reqBody)), Size: j.req.size, Truncated: j.req.cut()},
		Response: ArchivePart{Status: c.Status, Headers: scrubHeaders(j.resHead),
			Body: string(redact.ScrubJSON(resBody)), Size: j.res.size, Truncated: j.res.cut()},
	}
	if h := j.c.headers.masked(); h != nil {
		a.Upstream, a.UpstreamMore = h.Upstream, h.More
	}
	// as it reads on disk: a query's & and a body's <tags> as they are
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(a)
	if err == nil {
		archiveWrites.Lock()
		defer archiveWrites.Unlock()
		if j.w.generation != archiveGeneration.Load() || HidesRequestText() {
			return
		}
		err = j.w.to.Put(context.Background(), "archive/"+j.w.name+".json", buf.Bytes())
	}
	if err != nil {
		archiveFailed(j.w.name, err)
		return
	}
	archiveMu.Lock()
	archiveErr = ""
	archiveMu.Unlock()
}

func archiveFailed(name string, err error) {
	archiveQ.Lock()
	loseArchive(name, false)
	archiveQ.Unlock()
	archiveMu.Lock()
	defer archiveMu.Unlock()
	archiveErr, archiveErrAt = err.Error(), time.Now()
	log.Printf("request archive: %s not saved: %v", name, err)
}

// ArchiveError is the last write's failure, and when; "" once one after
// it went.
func ArchiveError() (string, time.Time) {
	archiveMu.Lock()
	defer archiveMu.Unlock()
	return archiveErr, archiveErrAt
}

func scrubHeaders(h http.Header) map[string][]string {
	out := make(map[string][]string, len(h))
	for k, vs := range h {
		s := make([]string, len(vs))
		for i, v := range vs {
			s[i] = redact.ScrubHeader(k, v)
		}
		out[k] = s
	}
	return out
}

// scrubQuery is a query string with the values of secret-named fields
// (key=, access_token=) and any secret in the others taken out.
func scrubQuery(q string) string {
	vs, err := url.ParseQuery(q)
	if err != nil {
		return redact.Scrub(q)
	}
	for k, v := range vs {
		for i := range v {
			if redact.SecretName(k) {
				v[i] = redact.Scrubbed
			} else {
				v[i] = redact.Scrub(v[i])
			}
		}
	}
	return vs.Encode()
}

// StopArchiveWrites invalidates requests that started before archiving was switched off.
func StopArchiveWrites() {
	archiveGeneration.Add(1)
	archiveWrites.Lock()
	archiveWrites.Unlock()
}

// ArchiveVersion is zero while content is hidden. Clearing or disabling the
// archive invalidates copies held by open session views.
func ArchiveVersion() uint64 {
	if HidesRequestText() {
		return 0
	}
	return archiveGeneration.Load() + 1
}
