package provider

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/yetone/magpie/internal/filelock"
)

// As with passedOnCards, the key's readings stay off the shared history
// endpoint and out of QuotaHistoryData, even for a full-access peer.
func remoteKeyHistoryPath() string {
	return filepath.Join(filepath.Dir(Path()), "remote-key-history.json")
}

func readRemoteKeyHistory() (quotaHist, error) {
	b, err := os.ReadFile(remoteKeyHistoryPath())
	if errors.Is(err, os.ErrNotExist) {
		return quotaHist{}, nil
	}
	if err != nil {
		return nil, err
	}
	var h quotaHist
	if err := json.Unmarshal(b, &h); err != nil {
		return nil, err
	}
	if h == nil {
		return nil, errors.New("invalid gateway key history")
	}
	return h, nil
}

func noteKeyReading(q SubscriptionQuota, fingerprint string) error {
	path := remoteKeyHistoryPath()
	unlock, ok := filelock.Lock(path+".lock", time.Second)
	if !ok {
		return errors.New("could not lock gateway key history")
	}
	defer unlock()
	h, err := readRemoteKeyHistory()
	if err != nil {
		return err
	}
	at := *q.ReadAt
	k := quotaHistKey(q.Provider, fingerprint)
	if h[k] == nil {
		h[k] = map[string][]QuotaPoint{}
	}
	for _, w := range q.Windows {
		if w.Limit <= 0 {
			continue
		}
		if p, ok := pointOf(w, at, at); ok {
			if w.StartsAt != nil {
				p.Start = w.StartsAt
			}
			h[k][w.Name] = addPoint(h[k][w.Name], p)
		}
	}
	h.prune(at)
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, b)
}

func remoteKeyHistories(ps []Provider, since time.Time) []QuotaHistory {
	h, err := readRemoteKeyHistory()
	if err != nil {
		log.Printf("reading gateway key history: %v", err)
		return nil
	}
	active := quotaHist{}
	for _, p := range ps {
		id := p.ID + "/" + remoteKeyCard
		names, keys := remoteKeys(p)
		for i, key := range keys {
			if ws := h[quotaHistKey(id, keyID(key))]; ws != nil {
				active[quotaHistKey(id, names[i])] = ws
			}
		}
	}
	return quotaHistories(active, since, "", "")
}

func cardsWithKeyLimits(cards, keys []SubscriptionQuota) []SubscriptionQuota {
	if len(cards) == 1 && cards[0].Error == errRemoteNothingRead {
		for _, key := range keys {
			if key.GatewayKey != nil && key.GatewayKey.Limited {
				return keys
			}
		}
	}
	return append(cards, keys...)
}
