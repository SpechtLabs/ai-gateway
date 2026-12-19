package catalog

import (
	"math/big"
)

// perMillion is the number of tokens rates refer to.
const perMillion = 1_000_000

// PerMillion converts a price for a number of tokens, as the providers write
// it, into US dollars per million tokens. It calculates with fractions, so
// `0.000000042` per token becomes exactly 0.042. Anything that isn't a price
// returns nil.
func PerMillion(amount string, tokens int64) *float64 {
	price, valid := new(big.Rat).SetString(amount)
	if !valid || price.Sign() < 0 || tokens <= 0 {
		return nil
	}

	rate, _ := price.Mul(price, big.NewRat(perMillion, tokens)).Float64()

	return &rate
}
