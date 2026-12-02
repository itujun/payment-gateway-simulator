package refund

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// fakeMerchants mengembalikan merchant atau err untuk GetMerchantByUserID dan mencatat userID
// yang dicari; lookups 0 berarti database merchant tidak pernah dibaca.
type fakeMerchants struct {
	merchant domain.Merchant
	err      error
	lookups  int
	userID   uuid.UUID
}

func (f *fakeMerchants) GetMerchantByAPIKeyHash(context.Context, string) (domain.Merchant, error) {
	return domain.Merchant{}, errors.New("not used by the refund usecase")
}

func (f *fakeMerchants) GetMerchantByUserID(_ context.Context, userID uuid.UUID) (domain.Merchant, error) {
	f.lookups++
	f.userID = userID
	return f.merchant, f.err
}

func (f *fakeMerchants) UpdateMerchantAPIKey(context.Context, uuid.UUID, string, string) error {
	return errors.New("not used by the refund usecase")
}

func (f *fakeMerchants) UpdateMerchantCallbackURL(context.Context, uuid.UUID, string) (domain.Merchant, error) {
	return domain.Merchant{}, errors.New("not used by the refund usecase")
}

// fakeRefunds mengembalikan result atau err dan mencatat permintaannya; req nil berarti
// repository tidak pernah dipanggil. Daftar refund memakai listResult, listErr, dan listCall.
type fakeRefunds struct {
	result domain.Refund
	err    error
	req    *domain.RefundRequest

	listResult []domain.MerchantRefund
	listErr    error
	listCall   *listCall
}

// listCall adalah argumen ListMerchantRefunds yang diterima fake.
type listCall struct {
	merchantID uuid.UUID
	page       domain.PageFilter
}

func (f *fakeRefunds) RefundPayment(_ context.Context, req domain.RefundRequest) (domain.Refund, error) {
	f.req = &req
	return f.result, f.err
}

func (f *fakeRefunds) ListMerchantRefunds(_ context.Context, merchantID uuid.UUID, page domain.PageFilter) ([]domain.MerchantRefund, error) {
	f.listCall = &listCall{merchantID: merchantID, page: page}
	return f.listResult, f.listErr
}

type countingNotifier struct{ n int }

func (c *countingNotifier) Notify() { c.n++ }

var tokoKopi = domain.Merchant{ID: uuid.New(), UserID: uuid.New(), BusinessName: "TokoKopi"}

func validInput() CreateInput {
	return CreateInput{
		MerchantUserID: tokoKopi.UserID,
		PaymentID:      uuid.New(),
		Reason:         "  barang rusak  ",
		ReferenceID:    uuid.New(),
	}
}

func TestCreate(t *testing.T) {
	in := validInput()
	reason := "barang rusak"
	// Refund failed juga hasil normal, bukan error: dicoba, dicatat, dan diberitahukan ke merchant.
	for _, status := range []domain.RefundStatus{domain.RefundSucceeded, domain.RefundFailed} {
		t.Run(string(status), func(t *testing.T) {
			want := domain.Refund{
				ID:               uuid.New(),
				PaymentRequestID: in.PaymentID,
				MerchantID:       tokoKopi.ID,
				Amount:           2_500_050,
				Status:           status,
				Reason:           &reason,
				ReferenceID:      in.ReferenceID,
			}
			if status == domain.RefundFailed {
				code := domain.RefundInsufficientMerchantBalance
				want.FailureCode = &code
			}
			merchants := &fakeMerchants{merchant: tokoKopi}
			refunds := &fakeRefunds{result: want}
			processed := &countingNotifier{}
			svc := NewService(merchants, refunds, processed)

			got, err := svc.Create(t.Context(), in)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if got.ID != want.ID || got.Status != want.Status || got.FailureCode != want.FailureCode {
				t.Errorf("refund = %+v, want the repository result %+v", got, want)
			}
			if merchants.userID != in.MerchantUserID {
				t.Errorf("looked up merchant of user %s, want %s", merchants.userID, in.MerchantUserID)
			}
			// MerchantID dari profil pemanggil, bukan dari input; Reason sudah di-trim.
			if refunds.req == nil {
				t.Fatal("repository was not called")
			}
			req := *refunds.req
			if req.PaymentRequestID != in.PaymentID || req.MerchantID != tokoKopi.ID || req.ReferenceID != in.ReferenceID ||
				req.Reason == nil || *req.Reason != reason {
				t.Errorf("repository request = %+v (reason %v), want invoice %s of merchant %s with reason %q",
					req, req.Reason, in.PaymentID, tokoKopi.ID, reason)
			}
			// Worker webhook dibangunkan sekali setelah refund COMMIT.
			if processed.n != 1 {
				t.Errorf("processed notified %d times, want 1", processed.n)
			}
		})
	}
}

func TestCreate_Reason(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want *string // nil = disimpan NULL
	}{
		{"empty", "", nil},
		{"spaces only", " \t\n ", nil},
		{"trimmed", "\t salah ukuran \n", new("salah ukuran")},
		// Batas dihitung per karakter seperti char_length: é = 1 karakter, 2 byte.
		{"max length in characters", strings.Repeat("é", MaxReasonLength), new(strings.Repeat("é", MaxReasonLength))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			refunds := &fakeRefunds{}
			in := validInput()
			in.Reason = tt.raw

			if _, err := NewService(&fakeMerchants{merchant: tokoKopi}, refunds, nil).Create(t.Context(), in); err != nil {
				t.Fatalf("Create: %v", err)
			}
			if refunds.req == nil {
				t.Fatal("repository was not called")
			}
			got := refunds.req.Reason
			if (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
				t.Errorf("reason = %v, want %v", got, tt.want)
			}
		})
	}
}

// Input yang pasti ditolak berhenti sebelum database dibaca, dan tidak membangunkan worker.
func TestCreate_InvalidInput(t *testing.T) {
	tooLong := validInput()
	tooLong.Reason = strings.Repeat("é", MaxReasonLength+1)
	// Tanpa ReferenceID semua refund akan berbagi uuid.Nil.
	noReference := validInput()
	noReference.ReferenceID = uuid.Nil

	tests := []struct {
		name string
		in   CreateInput
		want error
	}{
		{"reason too long", tooLong, ErrInvalidReason},
		{"missing reference", noReference, errMissingReference},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			merchants := &fakeMerchants{merchant: tokoKopi}
			refunds := &fakeRefunds{}
			processed := &countingNotifier{}

			_, err := NewService(merchants, refunds, processed).Create(t.Context(), tt.in)
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if merchants.lookups != 0 || refunds.req != nil || processed.n != 0 {
				t.Errorf("lookups, repository called, notified = %d, %v, %d, want 0, false, 0",
					merchants.lookups, refunds.req != nil, processed.n)
			}
		})
	}
}

// Akun bukan merchant atau nonaktif berhenti sebelum transaction refund dibuka.
func TestCreate_MerchantErrors(t *testing.T) {
	for _, want := range []error{domain.ErrMerchantNotFound, domain.ErrUserInactive, errors.New("database down")} {
		t.Run(want.Error(), func(t *testing.T) {
			refunds := &fakeRefunds{}
			processed := &countingNotifier{}
			svc := NewService(&fakeMerchants{err: want}, refunds, processed)

			got, err := svc.Create(t.Context(), validInput())
			if !errors.Is(err, want) {
				t.Errorf("err = %v, want %v", err, want)
			}
			if got != (domain.Refund{}) || refunds.req != nil || processed.n != 0 {
				t.Errorf("refund, repository called, notified = %+v, %v, %d, want empty, false, 0",
					got, refunds.req != nil, processed.n)
			}
		})
	}
}

// Error repository diteruskan apa adanya, supaya handler bisa memetakan masing-masing ke status
// HTTP-nya. Tidak ada refund yang tercatat, jadi worker tidak dibangunkan.
func TestCreate_RepositoryErrors(t *testing.T) {
	for _, want := range []error{
		domain.ErrPaymentRequestNotFound,
		domain.ErrReferenceReused,
		domain.ErrPaymentRequestAlreadyRefunded,
		domain.ErrPaymentRequestNotRefundable,
		domain.ErrMerchantInactive,
		errors.New("database down"),
	} {
		t.Run(want.Error(), func(t *testing.T) {
			processed := &countingNotifier{}
			svc := NewService(&fakeMerchants{merchant: tokoKopi}, &fakeRefunds{err: want}, processed)

			got, err := svc.Create(t.Context(), validInput())
			if !errors.Is(err, want) {
				t.Errorf("err = %v, want %v", err, want)
			}
			if got != (domain.Refund{}) || processed.n != 0 {
				t.Errorf("refund, notified = %+v, %d, want empty, 0", got, processed.n)
			}
		})
	}
}
