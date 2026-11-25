package wallet

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// validTransferInput mengembalikan input yang lolos semua pengecekan Service.
func validTransferInput() TransferInput {
	return TransferInput{
		SenderUserID:      uuid.New(),
		RecipientWalletID: uuid.New(),
		Amount:            "50000.5",
		ReferenceID:       uuid.New(),
	}
}

func TestTransfer_ForwardsRequest(t *testing.T) {
	in := validTransferInput()
	want := domain.Transfer{
		ReferenceID:        in.ReferenceID,
		SenderWalletID:     uuid.New(),
		RecipientWalletID:  in.RecipientWalletID,
		Amount:             5_000_050,
		SenderBalanceAfter: 9_994_999_950,
		CreatedAt:          time.Date(2026, 11, 25, 3, 0, 0, 0, time.UTC),
	}
	repo := &fakeWallets{transferResult: want}

	got, err := NewService(repo).Transfer(context.Background(), in)
	if err != nil {
		t.Fatalf("Transfer() error = %v", err)
	}
	if got != want {
		t.Errorf("transfer = %+v, want %+v", got, want)
	}

	if repo.transferReq == nil {
		t.Fatal("repository Transfer was not called")
	}
	wantReq := domain.TransferRequest{
		SenderUserID:      in.SenderUserID,
		RecipientWalletID: in.RecipientWalletID,
		// "50000.5" = Rp50.000,50 = 5.000.050 sen.
		Amount:      5_000_050,
		ReferenceID: in.ReferenceID,
	}
	if *repo.transferReq != wantReq {
		t.Errorf("repository got %+v, want %+v", *repo.transferReq, wantReq)
	}
}

// Input yang pasti ditolak tidak boleh sampai ke repository: tidak ada transaction dan lock
// yang dibuka untuk request yang sudah jelas salah.
func TestTransfer_RejectsBeforeRepository(t *testing.T) {
	tests := []struct {
		name    string
		modify  func(in *TransferInput)
		wantErr error
	}{
		{name: "zero", modify: func(in *TransferInput) { in.Amount = "0" }, wantErr: domain.ErrInvalidAmount},
		{name: "zero with cents", modify: func(in *TransferInput) { in.Amount = "0.00" }, wantErr: domain.ErrInvalidAmount},
		{name: "empty", modify: func(in *TransferInput) { in.Amount = "" }, wantErr: domain.ErrInvalidMoney},
		{name: "negative", modify: func(in *TransferInput) { in.Amount = "-100" }, wantErr: domain.ErrInvalidMoney},
		{name: "three decimals", modify: func(in *TransferInput) { in.Amount = "1.005" }, wantErr: domain.ErrInvalidMoney},
		{name: "thousand separator", modify: func(in *TransferInput) { in.Amount = "50.000,00" }, wantErr: domain.ErrInvalidMoney},
		{name: "scientific", modify: func(in *TransferInput) { in.Amount = "1e3" }, wantErr: domain.ErrInvalidMoney},
		{name: "missing reference", modify: func(in *TransferInput) { in.ReferenceID = uuid.Nil }, wantErr: errMissingReference},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := validTransferInput()
			tt.modify(&in)
			repo := &fakeWallets{}

			got, err := NewService(repo).Transfer(context.Background(), in)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if repo.transferReq != nil {
				t.Errorf("repository called with %+v, want no call", *repo.transferReq)
			}
			if got != (domain.Transfer{}) {
				t.Errorf("transfer = %+v, want zero value on error", got)
			}
		})
	}
}

func TestTransfer_RepositoryErrors(t *testing.T) {
	errDB := errors.New("connection refused")
	tests := []error{
		domain.ErrInsufficientBalance,
		domain.ErrRecipientNotFound,
		domain.ErrSelfTransfer,
		domain.ErrReferenceReused,
		domain.ErrUserInactive,
		// Gangguan database diteruskan apa adanya, tidak boleh menyamar jadi penolakan bisnis.
		errDB,
	}

	for _, repoErr := range tests {
		t.Run(repoErr.Error(), func(t *testing.T) {
			repo := &fakeWallets{err: repoErr}

			got, err := NewService(repo).Transfer(context.Background(), validTransferInput())

			if !errors.Is(err, repoErr) {
				t.Fatalf("err = %v, want %v", err, repoErr)
			}
			if got != (domain.Transfer{}) {
				t.Errorf("transfer = %+v, want zero value on error", got)
			}
		})
	}
}
