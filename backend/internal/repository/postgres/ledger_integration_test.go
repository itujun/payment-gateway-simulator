//go:build integration

package postgres

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres/sqlcgen"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
)

// createLedgerEntry dipanggil langsung (test internal package): lewat Transfer atau SimulatedTopup,
// cek reference_id di bawah gembok wallet selalu menolak lebih dulu, jadi lapis UNIQUE ini tidak
// pernah tercapai. Yang dibuktikan: UNIQUE (reference_id, type) diterjemahkan menjadi
// domain.ErrReferenceReused, dan hanya pelanggaran itu.
func TestCreateLedgerEntry_ReferenceReused(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	budi, err := NewUserRepository(pool).CreateUserWithWallet(ctx, "budi@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	wallet, err := NewWalletRepository(pool).GetWalletByUserID(ctx, budi.ID)
	if err != nil {
		t.Fatalf("get wallet: %v", err)
	}
	wallet.Balance = 5_000_000
	queries := sqlcgen.New(pool)
	reference := uuid.New()

	if _, err := createLedgerEntry(ctx, queries, wallet, domain.TransactionTopupSimulated, 5_000_000, reference); err != nil {
		t.Fatalf("first entry: %v", err)
	}

	// Reference dan jenis sama: UNIQUE menolak, dan penolakannya punya nama domain.
	_, err = createLedgerEntry(ctx, queries, wallet, domain.TransactionTopupSimulated, 5_000_000, reference)
	if !errors.Is(err, domain.ErrReferenceReused) {
		t.Errorf("same reference and type: err = %v, want ErrReferenceReused", err)
	}

	// Reference sama, jenis lain: boleh (transfer menulis transfer_out dan transfer_in satu reference).
	if _, err := createLedgerEntry(ctx, queries, wallet, domain.TransactionTransferIn, 1_000, reference); err != nil {
		t.Errorf("same reference, other type: %v", err)
	}

	// Pelanggaran lain (wallet tidak ada, FK) bukan reference ganda: diteruskan apa adanya.
	ghost := wallet
	ghost.ID = uuid.New()
	_, err = createLedgerEntry(ctx, queries, ghost, domain.TransactionTopupSimulated, 1_000, uuid.New())
	if err == nil || errors.Is(err, domain.ErrReferenceReused) {
		t.Errorf("unknown wallet: err = %v, want the foreign key error, not ErrReferenceReused", err)
	}

	var rows int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM transactions WHERE reference_id = $1", reference).Scan(&rows); err != nil {
		t.Fatalf("count entries: %v", err)
	}
	if rows != 2 {
		t.Errorf("entries with the reference = %d, want 2 (the rejected one is not stored)", rows)
	}
}
