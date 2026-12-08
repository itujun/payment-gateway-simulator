package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres/sqlcgen"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TopupRepository mengimplementasikan domain.TopupRepository di atas tabel topups (top-up lewat
// Midtrans). Top-up simulasi tidak memakai tabel ini; lihat WalletRepository.SimulatedTopup.
type TopupRepository struct {
	pool *pgxpool.Pool
}

// NewTopupRepository membuat TopupRepository di atas pool yang sudah terhubung.
func NewTopupRepository(pool *pgxpool.Pool) *TopupRepository {
	return &TopupRepository{pool: pool}
}

// CreateTopup mencatat top-up pending. Tanpa transaction dan lock: saldo tidak berubah, dan FK ke
// wallets sudah memastikan walletID ada. Status akun dicek pemanggil sebelumnya.
func (r *TopupRepository) CreateTopup(ctx context.Context, walletID uuid.UUID, amount domain.Money) (domain.Topup, error) {
	row, err := sqlcgen.New(r.pool).CreateTopup(ctx, sqlcgen.CreateTopupParams{
		WalletID: walletID,
		Amount:   numericFromMoney(amount),
	})
	if err != nil {
		return domain.Topup{}, fmt.Errorf("create topup: %w", err)
	}
	return toDomainTopup(row)
}

// AttachPaymentSession menyimpan sesi Snap. 0 baris berubah berarti ErrTopupNotPending.
func (r *TopupRepository) AttachPaymentSession(ctx context.Context, id uuid.UUID, session domain.PaymentSession) error {
	n, err := sqlcgen.New(r.pool).AttachTopupPaymentSession(ctx, sqlcgen.AttachTopupPaymentSessionParams{
		ID:          id,
		SnapToken:   session.Token,
		RedirectURL: session.RedirectURL,
	})
	if err != nil {
		return fmt.Errorf("attach topup %s payment session: %w", id, err)
	}
	if n == 0 {
		return domain.ErrTopupNotPending
	}
	return nil
}

// MarkTopupFailed mengubah top-up pending menjadi failed. 0 baris berubah berarti ErrTopupNotPending.
func (r *TopupRepository) MarkTopupFailed(ctx context.Context, id uuid.UUID) error {
	n, err := sqlcgen.New(r.pool).MarkTopupFailed(ctx, id)
	if err != nil {
		return fmt.Errorf("mark topup %s failed: %w", id, err)
	}
	if n == 0 {
		return domain.ErrTopupNotPending
	}
	return nil
}

// MarkTopupExpired mengubah top-up pending menjadi expired. 0 baris berubah berarti ErrTopupNotPending.
func (r *TopupRepository) MarkTopupExpired(ctx context.Context, id uuid.UUID) error {
	n, err := sqlcgen.New(r.pool).MarkTopupExpired(ctx, id)
	if err != nil {
		return fmt.Errorf("mark topup %s expired: %w", id, err)
	}
	if n == 0 {
		return domain.ErrTopupNotPending
	}
	return nil
}

// GetTopupByOrderID mencari top-up dari order ID Midtrans. pgx.ErrNoRows → ErrTopupNotFound.
func (r *TopupRepository) GetTopupByOrderID(ctx context.Context, orderID string) (domain.Topup, error) {
	row, err := sqlcgen.New(r.pool).GetTopupByOrderID(ctx, orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Topup{}, domain.ErrTopupNotFound
	}
	if err != nil {
		return domain.Topup{}, fmt.Errorf("get topup by order %s: %w", orderID, err)
	}
	return toDomainTopup(row)
}

// GetUserTopup membaca top-up milik userID. Tidak ada atau milik user lain → ErrTopupNotFound.
func (r *TopupRepository) GetUserTopup(ctx context.Context, userID, id uuid.UUID) (domain.Topup, error) {
	row, err := sqlcgen.New(r.pool).GetUserTopup(ctx, sqlcgen.GetUserTopupParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Topup{}, domain.ErrTopupNotFound
	}
	if err != nil {
		return domain.Topup{}, fmt.Errorf("get topup %s for user %s: %w", id, userID, err)
	}
	return toDomainTopup(row)
}

// CreditTopup menandai top-up paid dan mengkredit wallet-nya dalam satu transaction. Urutan lock
// topups → wallets (database-design Bagian 5): jalur lain yang memegang lock wallet (transfer,
// top-up simulasi) tidak pernah menunggu baris topups yang sudah ada, jadi tidak bisa deadlock.
func (r *TopupRepository) CreditTopup(ctx context.Context, id uuid.UUID) error {
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		queries := sqlcgen.New(tx)

		// Lock baris top-up dulu: notifikasi paid yang bersamaan menunggu di sini, lalu melihat
		// status yang sudah paid. Tanpa lock ini, keduanya membaca pending dan saldo bertambah dua kali.
		row, err := queries.LockTopupByID(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrTopupNotPending
		}
		if err != nil {
			return err
		}
		topup, err := toDomainTopup(row)
		if err != nil {
			return err
		}
		if topup.Status != domain.TopupPending {
			return domain.ErrTopupNotPending
		}

		// Status akun tidak dicek: berbeda dengan top-up simulasi yang diminta user sendiri, uang
		// ini sudah dibayar di Midtrans.
		walletRow, err := queries.LockWalletByID(ctx, topup.WalletID)
		if err != nil {
			return err // ErrNoRows mustahil: FK topups.wallet_id
		}
		w, err := toDomainWallet(walletRow.Wallet)
		if err != nil {
			return err
		}
		if err := w.Credit(topup.Amount); err != nil {
			return err
		}
		err = queries.UpdateWalletBalance(ctx, sqlcgen.UpdateWalletBalanceParams{
			ID:      w.ID,
			Balance: numericFromMoney(w.Balance),
		})
		if err != nil {
			return err
		}
		if _, err := createLedgerEntry(ctx, queries, w, domain.TransactionTopup, topup.Amount, topup.ID); err != nil {
			return err
		}
		return queries.MarkTopupPaid(ctx, topup.ID)
	})
	if err != nil {
		return fmt.Errorf("credit topup %s: %w", id, err)
	}
	return nil
}

// toDomainTopup menyalin baris topups ke entitas domain, dengan semua waktu dalam UTC. Error hanya
// muncul bila amount tidak bisa diubah ke Money tanpa kehilangan nilai.
func toDomainTopup(t sqlcgen.Topup) (domain.Topup, error) {
	amount, err := moneyFromNumeric(t.Amount)
	if err != nil {
		return domain.Topup{}, fmt.Errorf("topup %s amount: %w", t.ID, err)
	}
	topup := domain.Topup{
		ID:          t.ID,
		WalletID:    t.WalletID,
		OrderID:     t.OrderID,
		Amount:      amount,
		Status:      domain.TopupStatus(t.Status),
		SnapToken:   t.SnapToken,
		RedirectURL: t.RedirectURL,
		CreatedAt:   t.CreatedAt.UTC(),
		UpdatedAt:   t.UpdatedAt.UTC(),
	}
	if t.PaidAt != nil {
		// new(nilai) (Go 1.26+) membuat pointer ke salinan nilai, jadi waktu asli tidak ikut berubah.
		topup.PaidAt = new(t.PaidAt.UTC())
	}
	return topup, nil
}
