package provider

import (
	"github.com/yetone/magpie/internal/lazyre"
	"strconv"
	"strings"
)

var balanceNum = lazyre.New(`-?\d[\d,]*(?:\.\d+)?`)

// BalanceNumber is the amount a balance as a vendor tells it holds: "$12.34",
// "¥1,024.50", "CNY 8", "12.3k credits". A share ("45%"), or text with no
// number, is none.
func BalanceNumber(s string) (float64, bool) {
	if strings.Contains(s, "%") {
		return 0, false
	}
	loc := balanceNum.FindStringIndex(s)
	if loc == nil {
		return 0, false
	}
	n, err := strconv.ParseFloat(strings.ReplaceAll(s[loc[0]:loc[1]], ",", ""), 64)
	if err != nil {
		return 0, false
	}
	switch rest := strings.TrimSpace(s[loc[1]:]); {
	case strings.HasPrefix(rest, "k") || strings.HasPrefix(rest, "K"):
		n *= 1e3
	case strings.HasPrefix(rest, "M"):
		n *= 1e6
	}
	if !isAmount(n) {
		return 0, false
	}
	return n, true
}
