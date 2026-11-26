package wallet

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// fakeWallets menyimpan satu wallet di memori dan mencatat apa yang diminta.
// err dikembalikan oleh method mana pun yang dipanggil.
type fakeWallets struct {
	existing  *domain.Wallet
	err       error
	requested uuid.UUID

	// transferResult dikembalikan Transfer; transferReq nil berarti Transfer tidak dipanggil.
	transferResult domain.Transfer
	transferReq    *domain.TransferRequest

	// topupResult dikembalikan SimulatedTopup; topupReq nil berarti SimulatedTopup tidak dipanggil.
	topupResult domain.SimulatedTopup
	topupReq    *domain.SimulatedTopupRequest

	// listResult dikembalikan ListWalletTransactions; listFilter nil berarti tidak dipanggil.
	listResult   []domain.Transaction
	listErr      error
	listWalletID uuid.UUID
	listFilter   *domain.TransactionFilter
}

func (f *fakeWallets) GetWalletByUserID(_ context.Context, userID uuid.UUID) (domain.Wallet, error) {
	f.requested = userID
	if f.err != nil {
		return domain.Wallet{}, f.err
	}
	if f.existing == nil || f.existing.UserID != userID {
		return domain.Wallet{}, domain.ErrWalletNotFound
	}
	return *f.existing, nil
}

func (f *fakeWallets) Transfer(_ context.Context, req domain.TransferRequest) (domain.Transfer, error) {
	f.transferReq = &req
	if f.err != nil {
		return domain.Transfer{}, f.err
	}
	return f.transferResult, nil
}

func (f *fakeWallets) SimulatedTopup(_ context.Context, req domain.SimulatedTopupRequest) (domain.SimulatedTopup, error) {
	f.topupReq = &req
	if f.err != nil {
		return domain.SimulatedTopup{}, f.err
	}
	return f.topupResult, nil
}

func (f *fakeWallets) ListWalletTransactions(_ context.Context, walletID uuid.UUID, filter domain.TransactionFilter) ([]domain.Transaction, error) {
	f.listWalletID = walletID
	f.listFilter = &filter
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.listResult, nil
}

func TestGetWallet(t *testing.T) {
	now := time.Date(2026, 11, 19, 3, 0, 0, 0, time.UTC)
	existing := &domain.Wallet{
		ID:        uuid.New(),
		UserID:    uuid.New(),
		Balance:   15_000_050,
		CreatedAt: now,
		UpdatedAt: now,
	}
	errDB := errors.New("connection refused")

	tests := []struct {
		name    string
		repoErr error
		userID  uuid.UUID
		want    *domain.Wallet
		wantErr error
	}{
		{name: "own wallet", userID: existing.UserID, want: existing},
		{name: "no wallet", userID: uuid.New(), wantErr: domain.ErrWalletNotFound},
		{name: "disabled account", repoErr: domain.ErrUserInactive, userID: existing.UserID, wantErr: domain.ErrUserInactive},
		// Gangguan database diteruskan apa adanya, tidak boleh menyamar jadi wallet tidak ada.
		{name: "database error", repoErr: errDB, userID: existing.UserID, wantErr: errDB},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeWallets{existing: existing, err: tt.repoErr}

			got, err := NewService(repo).GetWallet(context.Background(), tt.userID)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if repo.requested != tt.userID {
				t.Errorf("repository asked for %s, want %s", repo.requested, tt.userID)
			}
			if tt.want != nil && got != *tt.want {
				t.Errorf("wallet = %+v, want %+v", got, *tt.want)
			}
			if tt.want == nil && got != (domain.Wallet{}) {
				t.Errorf("wallet = %+v, want zero value on error", got)
			}
		})
	}
}
