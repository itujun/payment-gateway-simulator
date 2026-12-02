package payment

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/callbackurl"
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
	return domain.Merchant{}, errors.New("not used by the payment usecase")
}

func (f *fakeMerchants) GetMerchantByUserID(_ context.Context, userID uuid.UUID) (domain.Merchant, error) {
	f.lookups++
	f.userID = userID
	return f.merchant, f.err
}

func (f *fakeMerchants) UpdateMerchantAPIKey(context.Context, uuid.UUID, string, string) error {
	return errors.New("not used by the payment usecase")
}

func (f *fakeMerchants) UpdateMerchantCallbackURL(context.Context, uuid.UUID, string) (domain.Merchant, error) {
	return domain.Merchant{}, errors.New("not used by the payment usecase")
}

// fakePayments mencatat draft yang diterima; draft nil berarti invoice tidak pernah disimpan.
type fakePayments struct {
	draft *domain.PaymentRequestDraft
	err   error

	// expireResults adalah jumlah yang dikembalikan ExpireDuePaymentRequests per panggilan,
	// berurutan; expireErr ikut dikembalikan pada hasil terakhir. expireCalls mencatat argumen
	// setiap panggilan.
	expireResults []int
	expireErr     error
	expireCalls   []expireCall

	// found dan foundErr dikembalikan GetPaymentRequestForCheckout; lookedUp mencatat ID-nya.
	found    domain.CheckoutInvoice
	foundErr error
	lookedUp uuid.UUID

	// checkoutResult dan checkoutErr dikembalikan Checkout; checkoutReq mencatat permintaannya
	// (nil = repository tidak dipanggil).
	checkoutResult domain.Checkout
	checkoutErr    error
	checkoutReq    *domain.CheckoutRequest

	// listResult dan listErr dikembalikan ListMerchantPaymentRequests; listCall mencatat argumennya
	// (nil = repository tidak dipanggil).
	listResult []domain.MerchantPaymentRequest
	listErr    error
	listCall   *listCall
}

type listCall struct {
	merchantID uuid.UUID
	page       domain.PageFilter
}

type expireCall struct {
	now   time.Time
	limit int
}

func (f *fakePayments) CreatePaymentRequest(_ context.Context, draft domain.PaymentRequestDraft) (domain.PaymentRequest, error) {
	f.draft = &draft
	if f.err != nil {
		return domain.PaymentRequest{}, f.err
	}
	return domain.PaymentRequest{
		ID:          uuid.New(),
		MerchantID:  draft.MerchantID,
		Amount:      draft.Amount,
		Description: draft.Description,
		CallbackURL: draft.CallbackURL,
		Status:      domain.PaymentRequestPending,
	}, nil
}

func (f *fakePayments) ExpireDuePaymentRequests(_ context.Context, now time.Time, limit int) (int, error) {
	f.expireCalls = append(f.expireCalls, expireCall{now: now, limit: limit})
	i := len(f.expireCalls) - 1
	switch {
	case i >= len(f.expireResults):
		return 0, errors.New("unexpected extra batch")
	case i == len(f.expireResults)-1:
		return f.expireResults[i], f.expireErr
	default:
		return f.expireResults[i], nil
	}
}

func (f *fakePayments) GetPaymentRequestForCheckout(_ context.Context, id uuid.UUID) (domain.CheckoutInvoice, error) {
	f.lookedUp = id
	return f.found, f.foundErr
}

func (f *fakePayments) ListMerchantPaymentRequests(_ context.Context, merchantID uuid.UUID, page domain.PageFilter) ([]domain.MerchantPaymentRequest, error) {
	f.listCall = &listCall{merchantID: merchantID, page: page}
	return f.listResult, f.listErr
}

func (f *fakePayments) Checkout(_ context.Context, req domain.CheckoutRequest) (domain.Checkout, error) {
	f.checkoutReq = &req
	return f.checkoutResult, f.checkoutErr
}

var (
	merchantUserID = uuid.New()
	merchantID     = uuid.New()
)

func tokoKopi(callbackURL *string) domain.Merchant {
	return domain.Merchant{ID: merchantID, UserID: merchantUserID, BusinessName: "TokoKopi", CallbackURL: callbackURL}
}

func validInput() CreateInput {
	return CreateInput{
		MerchantUserID: merchantUserID,
		Amount:         "25000.50",
		Description:    "  Kopi susu 2 gelas  ",
		CallbackURL:    "  https://toko.example/invoice-hook  ",
		ExpiresIn:      new(int64(900)),
	}
}

func TestCreate(t *testing.T) {
	merchants := &fakeMerchants{merchant: tokoKopi(new("https://toko.example/default-hook"))}
	payments := &fakePayments{}

	invoice, err := NewService(merchants, payments, Config{Callback: callbackurl.Policy{RequireHTTPS: true}}).Create(t.Context(), validInput())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if merchants.userID != merchantUserID {
		t.Errorf("merchant looked up for user %s, want %s", merchants.userID, merchantUserID)
	}
	draft := payments.draft
	if draft == nil {
		t.Fatal("CreatePaymentRequest not called")
	}
	if draft.MerchantID != merchantID || draft.Amount != 2_500_050 || draft.TTL != 15*time.Minute {
		t.Errorf("draft = %+v, want merchant %s, 2500050 cents, 15m", *draft, merchantID)
	}
	if draft.Description == nil || *draft.Description != "Kopi susu 2 gelas" {
		t.Errorf("description = %v, want trimmed Kopi susu 2 gelas", draft.Description)
	}
	// Callback dari request menang atas default merchant, dan sudah di-trim.
	if draft.CallbackURL != "https://toko.example/invoice-hook" {
		t.Errorf("callback url = %q, want the trimmed override", draft.CallbackURL)
	}
	if invoice.MerchantID != merchantID || invoice.Status != domain.PaymentRequestPending {
		t.Errorf("invoice = %+v, want the repository result", invoice)
	}
}

func TestCreate_Defaults(t *testing.T) {
	merchants := &fakeMerchants{merchant: tokoKopi(new("https://toko.example/default-hook"))}
	payments := &fakePayments{}
	in := CreateInput{MerchantUserID: merchantUserID, Amount: "10000", Description: " \t ", CallbackURL: "   "}

	if _, err := NewService(merchants, payments, Config{}).Create(t.Context(), in); err != nil {
		t.Fatalf("Create: %v", err)
	}
	draft := payments.draft
	if draft == nil {
		t.Fatal("CreatePaymentRequest not called")
	}
	if draft.Description != nil {
		t.Errorf("description = %q, want nil for blank text", *draft.Description)
	}
	if draft.CallbackURL != "https://toko.example/default-hook" {
		t.Errorf("callback url = %q, want the merchant default", draft.CallbackURL)
	}
	if draft.TTL != 24*time.Hour {
		t.Errorf("ttl = %v, want 24h when expires_in is not sent", draft.TTL)
	}
}

// Input yang pasti ditolak berhenti sebelum database dibaca.
func TestCreate_InvalidInput(t *testing.T) {
	tests := []struct {
		name   string
		edit   func(*CreateInput)
		policy callbackurl.Policy
		want   error
	}{
		{name: "amount not a number", edit: func(in *CreateInput) { in.Amount = "dua puluh" }, want: domain.ErrInvalidMoney},
		{name: "amount with three decimals", edit: func(in *CreateInput) { in.Amount = "10.505" }, want: domain.ErrInvalidMoney},
		{name: "negative amount", edit: func(in *CreateInput) { in.Amount = "-5000" }, want: domain.ErrInvalidMoney},
		{name: "zero amount", edit: func(in *CreateInput) { in.Amount = "0.00" }, want: domain.ErrInvalidAmount},
		{name: "description over limit", edit: func(in *CreateInput) { in.Description = strings.Repeat("é", 256) }, want: ErrInvalidDescription},
		{name: "callback not a url", edit: func(in *CreateInput) { in.CallbackURL = "toko.example/hook" }, want: callbackurl.ErrInvalid},
		{name: "callback http in production", edit: func(in *CreateInput) { in.CallbackURL = "http://toko.example/hook" }, policy: callbackurl.Policy{RequireHTTPS: true}, want: callbackurl.ErrHTTPSRequired},
		{name: "callback to localhost", edit: func(in *CreateInput) { in.CallbackURL = "http://localhost:9000/hook" }, want: callbackurl.ErrPrivateTarget},
		{name: "callback to cloud metadata", edit: func(in *CreateInput) { in.CallbackURL = "http://169.254.169.254/latest" }, want: callbackurl.ErrPrivateTarget},
		{name: "expires_in zero", edit: func(in *CreateInput) { in.ExpiresIn = new(int64(0)) }, want: ErrInvalidExpiresIn},
		{name: "expires_in negative", edit: func(in *CreateInput) { in.ExpiresIn = new(int64(-900)) }, want: ErrInvalidExpiresIn},
		{name: "expires_in below 5 minutes", edit: func(in *CreateInput) { in.ExpiresIn = new(int64(299)) }, want: ErrInvalidExpiresIn},
		{name: "expires_in above 7 days", edit: func(in *CreateInput) { in.ExpiresIn = new(int64(604_801)) }, want: ErrInvalidExpiresIn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			merchants := &fakeMerchants{merchant: tokoKopi(nil)}
			payments := &fakePayments{}
			in := validInput()
			tt.edit(&in)

			_, err := NewService(merchants, payments, Config{Callback: tt.policy}).Create(t.Context(), in)
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if merchants.lookups != 0 || payments.draft != nil {
				t.Errorf("lookups = %d, draft = %v, want the database untouched", merchants.lookups, payments.draft)
			}
		})
	}
}

// Batas diterima apa adanya. Angka ditulis literal supaya salah ketik konstanta ikut tertangkap.
func TestCreate_Limits(t *testing.T) {
	tests := []struct {
		name    string
		edit    func(*CreateInput)
		policy  callbackurl.Policy
		wantTTL time.Duration
	}{
		{name: "expires_in 5 minutes", edit: func(in *CreateInput) { in.ExpiresIn = new(int64(300)) }, wantTTL: 5 * time.Minute},
		{name: "expires_in 7 days", edit: func(in *CreateInput) { in.ExpiresIn = new(int64(604_800)) }, wantTTL: 7 * 24 * time.Hour},
		{name: "description 255 characters", edit: func(in *CreateInput) { in.Description = strings.Repeat("é", 255) }, wantTTL: 15 * time.Minute},
		{name: "callback http in development", edit: func(in *CreateInput) { in.CallbackURL = "http://toko.example:9000/hook" }, wantTTL: 15 * time.Minute},
		{name: "callback to localhost when allowed", edit: func(in *CreateInput) { in.CallbackURL = "http://localhost:9000/hook" }, policy: callbackurl.Policy{AllowPrivate: true}, wantTTL: 15 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payments := &fakePayments{}
			in := validInput()
			tt.edit(&in)

			if _, err := NewService(&fakeMerchants{merchant: tokoKopi(nil)}, payments, Config{Callback: tt.policy}).Create(t.Context(), in); err != nil {
				t.Fatalf("Create: %v", err)
			}
			if payments.draft == nil || payments.draft.TTL != tt.wantTTL {
				t.Errorf("draft = %+v, want ttl %v", payments.draft, tt.wantTTL)
			}
		})
	}
}

// Tanpa callback dari request maupun default merchant, invoice tidak dibuat.
func TestCreate_CallbackURLRequired(t *testing.T) {
	for _, def := range []*string{nil, new("")} {
		payments := &fakePayments{}
		in := validInput()
		in.CallbackURL = ""

		_, err := NewService(&fakeMerchants{merchant: tokoKopi(def)}, payments, Config{}).Create(t.Context(), in)
		if !errors.Is(err, ErrCallbackURLRequired) {
			t.Errorf("default %v: err = %v, want ErrCallbackURLRequired", def, err)
		}
		if payments.draft != nil {
			t.Errorf("default %v: payment request stored, want none", def)
		}
	}
}

// Error repository diteruskan apa adanya; handler yang memetakannya ke HTTP.
func TestCreate_RepositoryErrors(t *testing.T) {
	dbErr := errors.New("connection refused")
	tests := []struct {
		name        string
		merchantErr error
		paymentErr  error
		wantStored  bool
	}{
		{name: "merchant not found", merchantErr: domain.ErrMerchantNotFound},
		{name: "account inactive", merchantErr: domain.ErrUserInactive},
		{name: "merchant lookup failed", merchantErr: dbErr},
		{name: "insert failed", paymentErr: dbErr, wantStored: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			merchants := &fakeMerchants{merchant: tokoKopi(nil), err: tt.merchantErr}
			payments := &fakePayments{err: tt.paymentErr}

			_, err := NewService(merchants, payments, Config{}).Create(t.Context(), validInput())
			want := tt.merchantErr
			if want == nil {
				want = tt.paymentErr
			}
			if !errors.Is(err, want) {
				t.Errorf("err = %v, want %v", err, want)
			}
			if (payments.draft != nil) != tt.wantStored {
				t.Errorf("CreatePaymentRequest called = %v, want %v", payments.draft != nil, tt.wantStored)
			}
		})
	}
}
