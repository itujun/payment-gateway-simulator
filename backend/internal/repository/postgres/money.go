package postgres

import (
	"errors"
	"math/big"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/jackc/pgx/v5/pgtype"
)

// Money disimpan sebagai NUMERIC(19,2): 2 digit di belakang koma = sen.
const centsExp = -2

var (
	errMoneyNotFinite = errors.New("money: numeric is NULL, NaN, or infinite")
	errMoneyFraction  = errors.New("money: numeric has a fraction of a cent")
	errMoneyOverflow  = errors.New("money: numeric does not fit in int64 cents")
)

// numericFromMoney mengubah sen menjadi NUMERIC: 1050 sen = Int 1050, Exp -2 = 10.50.
func numericFromMoney(m domain.Money) pgtype.Numeric {
	return pgtype.Numeric{Int: big.NewInt(int64(m)), Exp: centsExp, Valid: true}
}

// moneyFromNumeric mengubah NUMERIC menjadi sen tanpa pembulatan. pgx menyimpan NUMERIC
// sebagai Int × 10^Exp, jadi sen = Int × 10^(Exp+2). Nilai yang tidak bisa disimpan tepat
// sebagai int64 sen dikembalikan sebagai error, bukan dipotong diam-diam:
// NUMERIC(19,2) menampung sampai ±10^19 sen, sedangkan int64 hanya ±9,2 × 10^18.
func moneyFromNumeric(n pgtype.Numeric) (domain.Money, error) {
	if !n.Valid || n.NaN || n.InfinityModifier != pgtype.Finite || n.Int == nil {
		return 0, errMoneyNotFinite
	}
	if n.Int.Sign() == 0 {
		return 0, nil
	}

	cents := new(big.Int).Set(n.Int)
	switch shift := n.Exp - centsExp; {
	case shift > 18:
		// |Int| ≥ 1, jadi nilainya sudah ≥ 10^19 sen: pasti lebih besar dari int64.
		return 0, errMoneyOverflow
	case shift > 0:
		cents.Mul(cents, pow10(shift))
	case shift < 0:
		var rem big.Int
		cents.QuoRem(cents, pow10(-shift), &rem)
		if rem.Sign() != 0 {
			return 0, errMoneyFraction
		}
	}

	if !cents.IsInt64() {
		return 0, errMoneyOverflow
	}
	return domain.Money(cents.Int64()), nil
}

func pow10(n int32) *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n)), nil)
}
