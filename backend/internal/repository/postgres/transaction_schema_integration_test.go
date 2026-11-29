//go:build integration

package postgres_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Repository ledger belum ada (dibuat bersama transfer di T1.10), jadi aturan tabel transactions
// diuji lewat SQL langsung. Aturan ini dijaga database, jadi berlaku walaupun kode aplikasi salah.

// entry adalah satu baris transactions; pointer nil berarti kolomnya NULL.
type entry struct {
	walletID, merchantID *uuid.UUID
	typ                  string
	amount, balanceAfter string
	referenceID          uuid.UUID
	paymentRequestID     *uuid.UUID
}

func TestTransactions_Constraints(t *testing.T) {
	pool := testdb.New(t)
	walletID, merchantID := ledgerOwners(t, pool)
	invoice := createPaymentRequest(t, pool, merchantID)

	// valid adalah baris sah; tiap kasus mengubah satu hal darinya.
	valid := func() entry {
		return entry{walletID: &walletID, typ: "topup_simulated", amount: "50000.00", balanceAfter: "50000.00", referenceID: uuid.New()}
	}
	missing := uuid.New()

	tests := []struct {
		name       string
		edit       func(*entry)
		code       string // SQLSTATE; kosong berarti INSERT harus berhasil
		constraint string
	}{
		{name: "wallet owner", edit: func(*entry) {}},
		{name: "merchant owner", edit: func(e *entry) {
			e.walletID, e.merchantID, e.typ, e.paymentRequestID = nil, &merchantID, "payment_in", &invoice
		}},
		{name: "no owner", edit: func(e *entry) { e.walletID = nil }, code: "23514", constraint: "chk_exactly_one_owner"},
		{name: "two owners", edit: func(e *entry) { e.merchantID = &merchantID }, code: "23514", constraint: "chk_exactly_one_owner"},
		{name: "unknown wallet", edit: func(e *entry) { e.walletID = &missing }, code: "23503", constraint: "transactions_wallet_id_fkey"},
		{name: "unknown merchant", edit: func(e *entry) { e.walletID, e.merchantID = nil, &missing }, code: "23503", constraint: "transactions_merchant_id_fkey"},
		{name: "unknown type", edit: func(e *entry) { e.typ = "withdrawal" }, code: "23514", constraint: "transactions_type_check"},
		{name: "zero amount", edit: func(e *entry) { e.amount = "0" }, code: "23514", constraint: "transactions_amount_check"},
		{name: "negative amount", edit: func(e *entry) { e.amount = "-1.00" }, code: "23514", constraint: "transactions_amount_check"},
		{name: "zero balance after", edit: func(e *entry) { e.typ, e.balanceAfter = "transfer_out", "0.00" }},
		{name: "negative balance after", edit: func(e *entry) { e.balanceAfter = "-0.01" }, code: "23514", constraint: "transactions_balance_after_check"},
		// 10^17 rupiah sudah di luar NUMERIC(19,2).
		{name: "amount too large", edit: func(e *entry) { e.amount = "100000000000000000.00" }, code: "22003"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := valid()
			tt.edit(&e)
			assertPgError(t, insertEntry(t, pool, e), tt.code, tt.constraint)
		})
	}
}

// Dua sisi transfer berbagi reference_id dengan jenis berbeda; event yang sama tidak bisa
// tercatat dua kali dengan jenis yang sama (backstop idempotency).
func TestTransactions_UniqueReferencePerType(t *testing.T) {
	pool := testdb.New(t)
	walletID, _ := ledgerOwners(t, pool)
	ref := uuid.New()

	out := entry{walletID: &walletID, typ: "transfer_out", amount: "10.00", balanceAfter: "0.00", referenceID: ref}
	in := out
	in.typ = "transfer_in"

	assertPgError(t, insertEntry(t, pool, out), "", "")
	assertPgError(t, insertEntry(t, pool, in), "", "")
	assertPgError(t, insertEntry(t, pool, out), "23505", "uq_transactions_reference_type")
}

// Ledger hanya boleh ditambah: UPDATE, DELETE, dan TRUNCATE ditolak trigger, bahkan untuk
// pemilik tabel, dan baris yang ada tetap utuh.
func TestTransactions_AppendOnly(t *testing.T) {
	pool := testdb.New(t)
	walletID, _ := ledgerOwners(t, pool)
	e := entry{walletID: &walletID, typ: "topup_simulated", amount: "10.00", balanceAfter: "10.00", referenceID: uuid.New()}
	assertPgError(t, insertEntry(t, pool, e), "", "")

	for _, sql := range []string{
		"UPDATE transactions SET amount = 999",
		"UPDATE transactions SET amount = 999 WHERE false",
		"DELETE FROM transactions",
		"TRUNCATE transactions",
	} {
		_, err := pool.Exec(t.Context(), sql)
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.Code != "P0001" {
			t.Errorf("%s: err = %v, want trigger rejection (P0001)", sql, err)
		}
	}

	if got := queryString(t, pool, "SELECT count(*)::text || ' ' || sum(amount)::text FROM transactions"); got != "1 10.00" {
		t.Errorf("rows after rejected changes = %q, want 1 row of 10.00", got)
	}
}

// ledgerOwners membuat satu wallet dan satu merchant sebagai pemilik baris ledger.
func ledgerOwners(t *testing.T, pool *pgxpool.Pool) (walletID, merchantID uuid.UUID) {
	t.Helper()
	user := createUser(t, pool, "budi@example.com")
	if err := pool.QueryRow(t.Context(), "SELECT id FROM wallets WHERE user_id = $1", user.ID).Scan(&walletID); err != nil {
		t.Fatalf("wallet id: %v", err)
	}
	_, merchant, err := postgres.NewUserRepository(pool).CreateUserWithMerchant(t.Context(), "toko@example.com", "hash", newMerchant("a"))
	if err != nil {
		t.Fatalf("create merchant: %v", err)
	}
	return walletID, merchant.ID
}

func insertEntry(t *testing.T, pool *pgxpool.Pool, e entry) error {
	t.Helper()
	_, err := pool.Exec(t.Context(), `
		INSERT INTO transactions (wallet_id, merchant_id, type, amount, balance_after, reference_id, payment_request_id)
		VALUES ($1, $2, $3, $4::numeric, $5::numeric, $6, $7)`,
		e.walletID, e.merchantID, e.typ, e.amount, e.balanceAfter, e.referenceID, e.paymentRequestID)
	return err
}

// assertPgError memastikan err adalah error PostgreSQL dengan kode (dan nama constraint, bila diisi)
// tertentu. code kosong berarti err harus nil.
func assertPgError(t *testing.T, err error, code, constraint string) {
	t.Helper()
	if code == "" {
		if err != nil {
			t.Errorf("err = %v, want nil", err)
		}
		return
	}
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	if !ok || pgErr.Code != code || (constraint != "" && pgErr.ConstraintName != constraint) {
		t.Errorf("err = %v, want SQLSTATE %s on constraint %q", err, code, constraint)
	}
}
