package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// TransactionType adalah jenis pergerakan saldo. Nilainya sama dengan CHECK di kolom transactions.type.
type TransactionType string

const (
	TransactionTopup          TransactionType = "topup"           // top-up lewat Midtrans
	TransactionTopupSimulated TransactionType = "topup_simulated" // top-up simulasi (feature flag)
	TransactionTransferIn     TransactionType = "transfer_in"     // wallet penerima transfer P2P
	TransactionTransferOut    TransactionType = "transfer_out"    // wallet pengirim transfer P2P
	TransactionPaymentIn      TransactionType = "payment_in"      // merchant menerima pembayaran invoice
	TransactionPaymentOut     TransactionType = "payment_out"     // wallet user membayar invoice
	TransactionRefundIn       TransactionType = "refund_in"       // wallet user menerima refund
	TransactionRefundOut      TransactionType = "refund_out"      // merchant mengembalikan dana
)

// Valid melaporkan apakah t salah satu jenis transaksi yang dikenal.
func (t TransactionType) Valid() bool {
	switch t {
	case TransactionTopup, TransactionTopupSimulated,
		TransactionTransferIn, TransactionTransferOut,
		TransactionPaymentIn, TransactionPaymentOut,
		TransactionRefundIn, TransactionRefundOut:
		return true
	}
	return false
}

// IsCredit melaporkan apakah t menambah saldo pemiliknya. Selain itu t mengurangi saldo.
// Amount selalu positif, jadi arah pergerakan hanya bisa dibaca dari jenisnya.
func (t TransactionType) IsCredit() bool {
	switch t {
	case TransactionTopup, TransactionTopupSimulated,
		TransactionTransferIn, TransactionPaymentIn, TransactionRefundIn:
		return true
	}
	return false
}

// Transaction adalah satu baris ledger: catatan permanen satu pergerakan saldo.
// Baris tidak pernah diubah atau dihapus; koreksi dicatat sebagai baris baru.
type Transaction struct {
	ID uuid.UUID
	// Tepat satu dari WalletID dan MerchantID terisi (constraint chk_exactly_one_owner).
	WalletID   *uuid.UUID
	MerchantID *uuid.UUID
	Type       TransactionType
	// Amount selalu positif; arahnya ditentukan Type.
	Amount Money
	// BalanceAfter adalah saldo pemilik tepat setelah baris ini, jadi audit tidak perlu
	// menjumlah ulang seluruh riwayat.
	BalanceAfter Money
	// ReferenceID mengaitkan baris-baris dari satu event (mis. dua sisi transfer).
	// Satu event tidak bisa tercatat dua kali dengan jenis yang sama (UNIQUE (reference_id, type)).
	ReferenceID uuid.UUID
	// PaymentRequestID terisi hanya untuk payment_* dan refund_*: invoice yang dibayar atau di-refund
	// (constraint chk_transactions_payment_request).
	PaymentRequestID *uuid.UUID
	CreatedAt        time.Time
}

// TransactionFilter memilih baris riwayat milik satu pemilik. Field kosong berarti tidak dibatasi.
type TransactionFilter struct {
	// Types kosong berarti semua jenis.
	Types []TransactionType
	// From inklusif dan To eksklusif: [From, To).
	From *time.Time
	To   *time.Time
	// Cursor nil berarti halaman pertama. Selain itu hanya baris yang lebih lama dari Cursor.
	Cursor *Cursor
	// Limit adalah jumlah baris maksimal, selalu lebih dari nol.
	Limit int
}

// AdminTransactionFilter memilih baris di daftar transaksi admin: filter riwayat biasa, ditambah
// pemilik yang boleh dipilih bebas karena admin melihat seluruh platform.
type AdminTransactionFilter struct {
	// WalletID dan MerchantID nil berarti semua pemilik. Usecase tidak pernah mengisi keduanya.
	WalletID   *uuid.UUID
	MerchantID *uuid.UUID
	TransactionFilter
}

// AdminTransaction adalah satu baris ledger di daftar admin, beserta email akun pemiliknya
// (pemilik wallet atau akun merchant), supaya admin tidak perlu mencocokkan ID sendiri.
type AdminTransaction struct {
	Transaction
	OwnerEmail string
}

// AdminTransactionRepository adalah akses admin ke ledger seluruh platform.
// Implementasinya *postgres.WalletRepository.
type AdminTransactionRepository interface {
	// ListAdminTransactions membaca satu halaman ledger yang cocok dengan filter, terbaru lebih dulu
	// (created_at lalu id, menurun), beserta email pemilik. Tanpa lock.
	ListAdminTransactions(ctx context.Context, filter AdminTransactionFilter) ([]AdminTransaction, error)
}
