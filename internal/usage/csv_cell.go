package usage

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// CSVHeader is the ledger's columns, as WriteCSV writes them.
var CSVHeader = []string{"time", "agent", "requested_model", "provider", "host", "model", "served_model", "swapped",
	"effort", "input_tokens", "output_tokens", "cache_write_tokens", "cache_read_tokens", "reasoning_tokens",
	"cost_usd", "duration_ms", "ttft_ms", "status", "error", "session", "kind", "provider_key_id", "provider_key_name", "provider_account", "route_id",
	"request_id", "endpoint", "error_message", "error_type", "source", "rejected", "session_provider", "session_account", "session_official_login", "caller_key_id", "caller_key_name", "response_id", "upstream",
	"cache_write_5m_tokens", "cache_write_1h_tokens", "tries", "handed_on", "tier_asked", "tier_sent", "tier_served", "upstream_stop", "credits", "sent_model"}

// WriteCSV writes rows as CSV, a header first (cache_write_tokens is every
// cache write, as it always was, and the last two columns split it into
// 5-minute and 1-hour writes): times in RFC 3339 with
// their offset, the cost in USD at the effective price (empty when unknown), error
// "true" for a call that failed: answered with a status of 400 or more, or
// ended by an error a session file tells (not one its agent canceled, whose
// status is 499: Record.Failed). tries is how many tries the
// gateway made at the request the row ends, when more than one, and
// handed_on "true" for the row of a try that failed and handed the request
// on: the request's outcome is the row with the same route_id after it.
// tier_asked, tier_sent and tier_served are the service tier the client
// asked for, the one sent on the row's try and the one the reply said it
// ran at, each empty when there was none (Record.TierAsked). credits is
// what the reply said the call cost in its plan's credits, empty when it
// said none (Record.Credits). sent_model is the model id the request went
// out to the vendor under, empty when it went as model (Record.Wire).
func WriteCSV(w io.Writer, rows []Row) error {
	return writeCSV(w, rows, false)
}

// WriteSheet protects each field before it reaches the CSV encoder.
func WriteSheet(w io.Writer, rows []Row) error {
	return writeCSV(w, rows, true)
}

func writeCSV(w io.Writer, rows []Row, sheet bool) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(CSVHeader); err != nil {
		return err
	}
	n := strconv.Itoa
	for _, r := range rows {
		cost := ""
		if r.Priced {
			cost = strconv.FormatFloat(r.Cost, 'f', 6, 64)
		}
		ttft := ""
		if r.TTFT > 0 {
			ttft = strconv.FormatInt(r.TTFT, 10)
		}
		tries := ""
		if r.Tries > 0 {
			tries = n(r.Tries)
		}
		credits := ""
		if r.Credits != nil {
			credits = strconv.FormatFloat(*r.Credits, 'f', -1, 64)
		}
		routeID := ""
		if r.RouteID != 0 {
			routeID = strconv.FormatInt(r.RouteID, 10)
		}
		if r.Source == "log" {
			r.Session = ""
		}
		cells := []string{r.Time.Format(time.RFC3339), r.Agent, r.Requested, r.Provider, r.Host, r.Model, r.Served,
			strconv.FormatBool(r.Swapped), r.Effort, n(r.Input), n(r.Output), n(r.CacheWrite), n(r.CacheRead), n(r.Reasoning),
			cost, strconv.FormatInt(r.Millis, 10), ttft, n(r.Status), strconv.FormatBool(r.Failed()), r.Session, r.Kind, r.ProviderKeyID, r.ProviderKeyName, r.Account(), routeID,
			r.RequestID, r.Endpoint, r.Error, r.ErrType, r.Source, strconv.FormatBool(r.IsRejected()), r.SessionProvider, r.SessionAccount, strconv.FormatBool(r.SessionOfficialLogin), r.CallerKeyID, r.CallerKeyName, r.ResponseID, r.Upstream,
			n(r.CacheWrite - min(r.CacheWrite1h, r.CacheWrite)), n(min(r.CacheWrite1h, r.CacheWrite)), tries, strconv.FormatBool(r.HandedOn),
			r.TierAsked, r.TierSent, r.TierServed, r.Stop, credits, r.Wire}
		if sheet {
			for i, value := range cells {
				cells[i] = csvCell(value)
			}
		}
		if err := cw.Write(cells); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// csvCell is s as a cell of a CSV file a spreadsheet opens. Excel, Numbers
// and Sheets run a cell that begins with =, +, - or @ as a formula, and a
// formula can send the cells beside it to a web address or open a file on
// somebody's share. A row holds words others chose: the model a relay says
// it served, a vendor's error, the model a caller on the network asked for.
// So such a cell gets a ' first, which a spreadsheet shows as text.
//
// Where the comma is the decimal mark a spreadsheet splits a row at ; and,
// the quotes round the cell being none to it there, at the cell's own line
// breaks too, so what follows one of them begins a cell as well.
//
// What +, - or @ begins is left as it is when it can only be a number or a
// name: -1.5, a phone number's account, @cf/meta/llama-3.1-8b-instruct.
func csvCell(s string) string {
	var b strings.Builder
	from, begins := 0, true
	for i, r := range s {
		// by its bytes in s: one that isn't UTF-8 is read as a wider rune
		if _, n := utf8.DecodeRuneInString(s[i:]); begins && opensFormula(r, s[i+n:]) {
			b.WriteString(s[from:i])
			b.WriteByte('\'')
			from = i
		}
		// blanks, control characters and quotes at a cell's start may be
		// dropped before it is read
		begins = r == ';' || r == '\t' || r == '\n' || r == '\r' ||
			begins && (unicode.IsSpace(r) || unicode.IsControl(r) || r == '"' || r == '\ufeff')
	}
	if b.Len() == 0 {
		return s
	}
	b.WriteString(s[from:])
	return b.String()
}

// opensFormula is whether a cell that begins with r, then rest, is run as a
// formula that can do more than sums. The wide forms count: a spreadsheet
// in Chinese or Japanese takes them for the plain ones.
func opensFormula(r rune, rest string) bool {
	switch r {
	case '=', '＝':
		return true
	case '+', '-', '@', '＋', '－', '＠':
		return strings.ContainsFunc(rest, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" ._/:-+@", r)
		})
	}
	return false
}
