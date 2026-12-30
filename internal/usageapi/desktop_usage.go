package usageapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"

	"github.com/yetone/magpie/internal/shelf"
)

// LedgerHere is the request ledger for this computer's own window.
type LedgerHere struct {
	Ledger
	Remotes  []RemoteState `json:"remotes,omitempty"`
	ChartKey string        `json:"chartKey,omitempty"`
}

var ledgerBuffers = shelf.Of[bytes.Buffer]{New: func() *bytes.Buffer { return new(bytes.Buffer) }}

// WriteJSON identifies the chart by its exact bytes, including labels and
// prices. The rows and totals are always sent, even when the chart matches.
func (p LedgerHere) WriteJSON(w io.Writer, have string) error {
	buf := ledgerBuffers.Get()
	buf.Reset()
	defer func() {
		if buf.Cap() <= 4<<20 {
			ledgerBuffers.Put(buf)
		}
	}()
	enc := json.NewEncoder(buf)
	if err := enc.Encode(p.ledgerChart); err != nil {
		return err
	}
	sum := sha256.Sum256(buf.Bytes())
	p.ChartKey = hex.EncodeToString(sum[:])
	p.ledgerChart = ledgerChart{}
	if have == p.ChartKey || bytes.Equal(buf.Bytes(), []byte("{}\n")) {
		return json.NewEncoder(w).Encode(p)
	}

	// Join the two encoded objects without copying or re-encoding the chart.
	n := buf.Len()
	if err := enc.Encode(p); err != nil {
		return err
	}
	chart, page := buf.Bytes()[:n], bytes.TrimSuffix(buf.Bytes()[n:], []byte("\n"))
	page[len(page)-1] = ','
	if _, err := w.Write(page); err != nil {
		return err
	}
	_, err := w.Write(chart[1:])
	return err
}
