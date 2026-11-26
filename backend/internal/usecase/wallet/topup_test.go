package wallet

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// validTopupInput mengembalikan input yang lolos semua pengecekan Service.
func validTopupInput() SimulatedTopupInput {
	return SimulatedTopupInput{
		UserID:      uuid.New(),
		Amount:      "50000",
		ReferenceID: uuid.New(),
	}
}

func TestSimulatedTopup_ForwardsRequest(t *testing.T) {
	in := validTopupInput()
	want := domain.SimulatedTopup{
		ReferenceID:  in.ReferenceID,
		WalletID:     uuid.New(),
		Amount:       5_000_000,
		BalanceAfter: 15_000_000,
		CreatedAt:    time.Date(2026, 11, 26, 3, 0, 0, 0, time.UTC),
	}
	repo := &fakeWallets{topupResult: want}

	got, err := NewService(repo).SimulatedTopup(context.Background(), in)
	if err != nil {
		t.Fatalf("SimulatedTopup() error = %v", err)
	}
	if got != want {
		t.Errorf("topup = %+v, want %+v", got, want)
	}

	if repo.topupReq == nil {
		t.Fatal("repository SimulatedTopup was not called")
	}
	wantReq := domain.SimulatedTopupRequest{
		UserID: in.UserID,
		// "50000" = Rp50.000 = 5.000.000 sen.
		Amount:      5_000_000,
		ReferenceID: in.ReferenceID,
	}
	if *repo.topupReq != wantReq {
		t.Errorf("repository got %+v, want %+v", *repo.topupReq, wantReq)
	}
}

// Batas minimal dan maksimal termasuk nominal yang sah; ".00" tetap rupiah utuh.
func TestParseTopupAmount_Accepts(t *testing.T) {
	tests := []struct {
		in   string
		want domain.Money
	}{
		{in: "10000", want: minTopupAmount},
		{in: "10000.00", want: minTopupAmount},
		{in: "10000.0", want: minTopupAmount},
		{in: "250000", want: 25_000_000},
		{in: "10000000", want: maxTopupAmount},
		{in: "10000000.00", want: maxTopupAmount},
	}

	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := parseTopupAmount(tt.in)
			if err != nil {
				t.Fatalf("parseTopupAmount(%q) error = %v", tt.in, err)
			}
			if got != tt.want {
				t.Errorf("parseTopupAmount(%q) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}

// Input yang pasti ditolak tidak boleh sampai ke repository: tidak ada transaction dan lock
// yang dibuka untuk request yang sudah jelas salah.
func TestSimulatedTopup_RejectsBeforeRepository(t *testing.T) {
	tests := []struct {
		name    string
		modify  func(in *SimulatedTopupInput)
		wantErr error
	}{
		{name: "zero", modify: func(in *SimulatedTopupInput) { in.Amount = "0" }, wantErr: domain.ErrInvalidTopupAmount},
		{name: "one cent below minimum", modify: func(in *SimulatedTopupInput) { in.Amount = "9999.99" }, wantErr: domain.ErrInvalidTopupAmount},
		{name: "one rupiah below minimum", modify: func(in *SimulatedTopupInput) { in.Amount = "9999" }, wantErr: domain.ErrInvalidTopupAmount},
		{name: "one rupiah above maximum", modify: func(in *SimulatedTopupInput) { in.Amount = "10000001" }, wantErr: domain.ErrInvalidTopupAmount},
		{name: "one cent above maximum", modify: func(in *SimulatedTopupInput) { in.Amount = "10000000.01" }, wantErr: domain.ErrInvalidTopupAmount},
		{name: "fraction of rupiah", modify: func(in *SimulatedTopupInput) { in.Amount = "50000.50" }, wantErr: domain.ErrInvalidTopupAmount},
		{name: "one cent", modify: func(in *SimulatedTopupInput) { in.Amount = "50000.01" }, wantErr: domain.ErrInvalidTopupAmount},
		{name: "empty", modify: func(in *SimulatedTopupInput) { in.Amount = "" }, wantErr: domain.ErrInvalidMoney},
		{name: "negative", modify: func(in *SimulatedTopupInput) { in.Amount = "-50000" }, wantErr: domain.ErrInvalidMoney},
		{name: "thousand separator", modify: func(in *SimulatedTopupInput) { in.Amount = "50.000,00" }, wantErr: domain.ErrInvalidMoney},
		{name: "missing reference", modify: func(in *SimulatedTopupInput) { in.ReferenceID = uuid.Nil }, wantErr: errMissingReference},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := validTopupInput()
			tt.modify(&in)
			repo := &fakeWallets{}

			got, err := NewService(repo).SimulatedTopup(context.Background(), in)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if repo.topupReq != nil {
				t.Errorf("repository called with %+v, want no call", *repo.topupReq)
			}
			if got != (domain.SimulatedTopup{}) {
				t.Errorf("topup = %+v, want zero value on error", got)
			}
		})
	}
}

func TestSimulatedTopup_RepositoryErrors(t *testing.T) {
	errDB := errors.New("connection refused")
	tests := []error{
		domain.ErrWalletNotFound,
		domain.ErrUserInactive,
		domain.ErrBalanceLimitExceeded,
		domain.ErrReferenceReused,
		// Gangguan database diteruskan apa adanya, tidak boleh menyamar jadi penolakan bisnis.
		errDB,
	}

	for _, repoErr := range tests {
		t.Run(repoErr.Error(), func(t *testing.T) {
			repo := &fakeWallets{err: repoErr}

			got, err := NewService(repo).SimulatedTopup(context.Background(), validTopupInput())

			if !errors.Is(err, repoErr) {
				t.Fatalf("err = %v, want %v", err, repoErr)
			}
			if got != (domain.SimulatedTopup{}) {
				t.Errorf("topup = %+v, want zero value on error", got)
			}
		})
	}
}
