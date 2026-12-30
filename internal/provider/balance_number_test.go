package provider

import (
	"strings"
	"testing"
)

func TestBalanceNumber(t *testing.T) {
	for s, want := range map[string]float64{
		"$12.34": 12.34, "¥1,024.50": 1024.5, "CNY 8": 8, "12.3k credits": 12300, "$-3.20": -3.2, "2M tokens": 2e6,
	} {
		if n, ok := BalanceNumber(s); !ok || n != want {
			t.Errorf("BalanceNumber(%q) = %v, %v; want %v", s, n, ok, want)
		}
	}
	huge := "9" + strings.Repeat("0", 305) // a float64 still, not once it is a million of them
	for _, s := range []string{"45%", "", "unlimited", huge + "M", huge + "k", "$" + huge} {
		if _, ok := BalanceNumber(s); ok {
			t.Errorf("BalanceNumber(%q) read a number", s)
		}
	}
}
