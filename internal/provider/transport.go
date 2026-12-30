package provider

import (
	"net/http"

	"github.com/yetone/magpie/internal/probelog"
)

// Transport binds one selected account. Do returns its response with the stream unread.
type Transport struct {
	client   *http.Client
	account  *Account
	id, name string
}

func (p *Provider) Transport(client *http.Client) Transport {
	if p.Account != nil && p.Account.transport != nil {
		return Transport{account: p.Account, id: p.ID, name: p.Name}
	}
	return Transport{client: Keyed(client)}
}

func (t Transport) Do(req *http.Request) (*http.Response, error) {
	if t.account != nil {
		return probelog.Send(req, t.fetch)
	}
	req.Header.Del(ConversationHeader)
	return probelog.Send(req, t.client.Do)
}
