package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Wallet adalah dompet milik User ber-role user (relasi 1:1).
// Balance tidak pernah diubah tanpa mencatat baris Transaction di transaction yang sama.
type Wallet struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	Balance   Money
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Debit mengurangi saldo sebesar amount. Error: ErrInvalidAmount bila amount tidak lebih dari nol,
// ErrInsufficientBalance bila saldo kurang. Saldo tidak berubah bila ada error.
func (w *Wallet) Debit(amount Money) error {
	balance, err := subtractFromBalance(w.Balance, amount)
	if err != nil {
		return err
	}
	w.Balance = balance
	return nil
}

// Credit menambah saldo sebesar amount. Error: ErrInvalidAmount bila amount tidak lebih dari nol,
// ErrBalanceLimitExceeded bila hasilnya melewati MaxMoney. Saldo tidak berubah bila ada error.
func (w *Wallet) Credit(amount Money) error {
	balance, err := addToBalance(w.Balance, amount)
	if err != nil {
		return err
	}
	w.Balance = balance
	return nil
}

// subtractFromBalance adalah aturan Debit yang dipakai bersama wallet dan merchant: amount harus
// lebih dari nol, dan saldo tidak boleh menjadi negatif.
func subtractFromBalance(balance, amount Money) (Money, error) {
	if amount <= 0 {
		return balance, ErrInvalidAmount
	}
	if balance < amount {
		return balance, ErrInsufficientBalance
	}
	return balance - amount, nil
}

// addToBalance adalah aturan Credit yang dipakai bersama wallet dan merchant: amount harus lebih
// dari nol, dan hasilnya tidak boleh melewati MaxMoney.
func addToBalance(balance, amount Money) (Money, error) {
	if amount <= 0 {
		return balance, ErrInvalidAmount
	}
	// Ditulis sebagai pengurangan: balance + amount sendiri bisa meluap sebelum sempat dibandingkan.
	if balance > MaxMoney-amount {
		return balance, ErrBalanceLimitExceeded
	}
	return balance + amount, nil
}

// WalletRepository membaca dan mengubah wallet user.
type WalletRepository interface {
	// GetWalletByUserID mengambil wallet milik akun userID. Error yang mungkin:
	//   - ErrWalletNotFound: akun tidak ada, atau bukan role user (merchant dan admin tidak punya wallet).
	//   - ErrUserInactive: akun pemilik wallet sudah dinonaktifkan.
	GetWalletByUserID(ctx context.Context, userID uuid.UUID) (Wallet, error)

	// Transfer memindahkan saldo dari wallet milik req.SenderUserID ke req.RecipientWalletID dalam
	// satu transaction, dan mencatat dua baris ledger (transfer_out dan transfer_in) dengan
	// req.ReferenceID. Bila ReferenceID itu sudah tercatat untuk transfer yang sama, transfer lama
	// dikembalikan tanpa memindahkan saldo lagi. Error yang mungkin:
	//   - ErrWalletNotFound: pengirim tidak punya wallet.
	//   - ErrUserInactive: akun pengirim sudah dinonaktifkan.
	//   - ErrSelfTransfer: wallet tujuan adalah wallet pengirim.
	//   - ErrRecipientNotFound: wallet tujuan tidak ada atau pemiliknya nonaktif.
	//   - ErrInvalidAmount, ErrInsufficientBalance, ErrBalanceLimitExceeded: dari Debit dan Credit.
	//   - ErrReferenceReused: ReferenceID sudah tercatat untuk operasi dengan isi berbeda.
	Transfer(ctx context.Context, req TransferRequest) (Transfer, error)

	// SimulatedTopup menambah saldo wallet milik req.UserID dalam satu transaction, dan mencatat satu
	// baris ledger topup_simulated dengan req.ReferenceID. Bila ReferenceID itu sudah tercatat untuk
	// top-up yang sama, top-up lama dikembalikan tanpa menambah saldo lagi. Error yang mungkin:
	//   - ErrWalletNotFound: akun tidak punya wallet.
	//   - ErrUserInactive: akun sudah dinonaktifkan.
	//   - ErrInvalidAmount, ErrBalanceLimitExceeded: dari Credit.
	//   - ErrReferenceReused: ReferenceID sudah tercatat untuk operasi dengan isi berbeda.
	SimulatedTopup(ctx context.Context, req SimulatedTopupRequest) (SimulatedTopup, error)

	// ListWalletTransactions mengambil paling banyak f.Limit baris ledger milik walletID yang lolos
	// filter f, terbaru lebih dulu (created_at, lalu id, menurun). Wallet yang tidak ada menghasilkan
	// slice kosong, bukan error: pemanggil yang memastikan walletID milik user yang meminta.
	ListWalletTransactions(ctx context.Context, walletID uuid.UUID, f TransactionFilter) ([]Transaction, error)
}
