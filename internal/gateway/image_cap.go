package gateway

import (
	"bytes"

	"crypto/sha256"
	"log"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// imageOverCap stands where an image over the cap was left out. It goes
// to the vendor, so it names neither magpie nor the vendor.
const imageOverCap = "[An earlier image was omitted here to keep this request within the model's image limit.]"

func copilotAccount(p provider.Provider) bool {
	return p.Account != nil && p.Account.Agent == "copilot"
}

// userImageCap looks up the vendor's model name in the user's limits,
// which may use the id listed in magpie (SetModelID).
func userImageCap(p provider.Provider, model string) int {
	if len(p.MaxImages) == 0 {
		return 0
	}
	if n := p.MaxImages[model]; n > 0 {
		return n
	}
	modelIDs := settings.Ref().ModelIDs
	for id, n := range p.MaxImages {
		if id != "*" && n > 0 && provider.UpstreamNameIn(modelIDs, p.ID, id) == model {
			return n
		}
	}
	return p.MaxImages["*"]
}

func withinImageCap(p provider.Provider, to provider.Protocol, path, model string, body []byte) []byte {
	if countsTokens(path) {
		return body
	}
	n := userImageCap(p, model)
	if n <= 0 {
		return body
	}
	out, left, ok := withoutImagesOver(to, body, n)
	if ok && left > 0 {
		log.Printf("%s: the request has more images than the %d %s takes; %d earlier ones left out", p.Name, n, model, left)
		return out
	}
	return body
}

// imageShownLater stands where an image was left out that the request
// carries again further on, byte for byte. It goes to the vendor, so it
// names neither magpie nor the vendor.
const imageShownLater = "[This image is omitted here; the same image appears again later in this conversation.]"

// withoutImagesOver is body brought to most images, the rest of it byte
// for byte as it came: first an image the conversation carries again
// later, byte for byte (a screenshot read twice, an image attached again),
// is left out where it came earlier for imageShownLater, and then, while
// still over, the oldest history images are left out for imageOverCap,
// with every earlier copy of one. The latest user message is kept whole.
// ok is false, and body as it came, when leaving every earlier one out
// doesn't bring it there.
func withoutImagesOver(to provider.Protocol, body []byte, most int) (out []byte, left int, ok bool) {
	all := bodyImages(to, body, true, imageOverCap)
	if len(all) <= most {
		return body, 0, true
	}
	history, gone := map[int]bool{}, map[int]string{}
	for _, im := range bodyImages(to, body, false, imageOverCap) {
		history[im.at], gone[im.at] = true, im.with
	}
	later := map[int]string{}
	for _, im := range bodyImages(to, body, true, imageShownLater) {
		later[im.at] = im.with
	}
	// each image once, by its bytes, at the last place it is shown: an
	// image of the latest user message there, which is kept whole, and
	// each of those its own
	hashes := make([][32]byte, len(all))
	latest := 0
	inLatest := map[[32]byte]bool{}
	copiesOf := map[[32]byte][]int{}
	for i, im := range all {
		h := sha256.Sum256(body[im.at:im.end])
		hashes[i] = h
		if history[im.at] {
			copiesOf[h] = append(copiesOf[h], im.at)
		} else {
			latest++
			inLatest[h] = true
		}
	}
	// the history's images, oldest first by the last place each is shown
	var hist [][]int
	for i, im := range all {
		h := hashes[i]
		if c := copiesOf[h]; history[im.at] && !inLatest[h] && c[len(c)-1] == im.at {
			hist = append(hist, c)
		}
	}
	over := latest + len(hist) - most
	if over > len(hist) {
		return body, 0, false
	}
	with := map[int]string{}
	for h, c := range copiesOf {
		if inLatest[h] {
			for _, at := range c {
				with[at] = later[at]
			}
		}
	}
	for i, c := range hist {
		for j, at := range c {
			switch {
			case i < over:
				with[at] = gone[at]
			case j < len(c)-1:
				with[at] = later[at]
			}
		}
	}
	var b bytes.Buffer
	b.Grow(len(body))
	last := 0
	for _, im := range all {
		if w, ok := with[im.at]; ok {
			b.Write(body[last:im.at])
			b.WriteString(w)
			last = im.end
		}
	}
	b.Write(body[last:])
	return b.Bytes(), len(with), true
}
