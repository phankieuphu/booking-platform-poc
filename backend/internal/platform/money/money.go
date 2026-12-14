// Package money holds integer minor-unit amounts and the rounding rules used by pricing.
package money

// MaxMinor bounds amounts so they stay exact in a JavaScript number (2^53 - 1).
const MaxMinor int64 = 9007199254740991

// Money is the wire representation { amountMinor, currency }.
type Money struct {
	AmountMinor int64  `json:"amountMinor"`
	Currency    string `json:"currency"`
}

// New builds a Money value.
func New(amount int64, currency string) Money { return Money{AmountMinor: amount, Currency: currency} }

// Input is a money value supplied by a client.
type Input struct {
	AmountMinor int64  `json:"amountMinor" binding:"required,gt=0,lte=9007199254740991"`
	Currency    string `json:"currency" binding:"required,currency"`
}

// ApplyBps returns amount * bps / 10000 rounded half away from zero.
func ApplyBps(amount, bps int64) int64 {
	n := amount * bps
	if n >= 0 {
		return (n + 5000) / 10000
	}
	return -((-n + 5000) / 10000)
}

// Allocate splits total across n parts so the parts sum exactly to total; earlier parts receive
// the remainder. Used to spread a fixed discount across nights.
func Allocate(total int64, n int) []int64 {
	if n <= 0 {
		return nil
	}
	out := make([]int64, n)
	base, rem := total/int64(n), total%int64(n)
	for i := range out {
		out[i] = base
		if int64(i) < rem {
			out[i]++
		}
	}
	return out
}
