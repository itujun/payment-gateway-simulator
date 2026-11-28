package wallet

import (
	"errors"
	"strings"
	"testing"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

const notificationBody = `{"order_id":"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f","transaction_status":"settlement"}`

// newNotificationFixture: top-up Rp50.000 dengan status topupStatus, dan gateway yang menjawab
// outcome untuk nominal yang sama.
func newNotificationFixture(topupStatus domain.TopupStatus, outcome domain.PaymentOutcome, gatewayStatus string) topupFixture {
	f := newTopupFixture()
	f.topup.Status = topupStatus
	f.topups.byOrder = &f.topup
	f.gateway.notification = domain.PaymentNotification{OrderID: f.topup.OrderID}
	f.gateway.status = domain.PaymentStatus{
		OrderID:       f.topup.OrderID,
		Amount:        f.topup.Amount,
		Outcome:       outcome,
		GatewayStatus: gatewayStatus,
	}
	return f
}

// markedCalls menjumlah semua perubahan status top-up, termasuk kredit.
func (f topupFixture) markedCalls() int {
	return f.topups.markCalls + f.topups.expireCalls + f.topups.creditCalls
}

func TestHandleNotification_AppliesFinalStatus(t *testing.T) {
	tests := []struct {
		name          string
		outcome       domain.PaymentOutcome
		gatewayStatus string
		wantFailed    bool
		wantExpired   bool
		wantCredited  bool
	}{
		{"expire", domain.PaymentExpired, "expire", false, true, false},
		{"cancel", domain.PaymentFailed, "cancel", true, false, false},
		{"deny", domain.PaymentFailed, "deny", true, false, false},
		{"settlement", domain.PaymentPaid, "settlement", false, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newNotificationFixture(domain.TopupPending, tt.outcome, tt.gatewayStatus)

			got, err := f.service().HandleNotification(t.Context(), []byte(notificationBody))
			if err != nil {
				t.Fatalf("HandleNotification: %v", err)
			}
			if !got.Applied {
				t.Error("Applied = false, want true")
			}
			if got.Topup != f.topup || got.Status != f.gateway.status {
				t.Errorf("result = %+v, want the top-up before the change and the gateway status", got)
			}
			if gotFailed := f.topups.markCalls == 1 && f.topups.markedID == f.topup.ID; gotFailed != tt.wantFailed {
				t.Errorf("MarkTopupFailed called on the top-up = %v, want %v", gotFailed, tt.wantFailed)
			}
			if gotExpired := f.topups.expireCalls == 1 && f.topups.expiredID == f.topup.ID; gotExpired != tt.wantExpired {
				t.Errorf("MarkTopupExpired called on the top-up = %v, want %v", gotExpired, tt.wantExpired)
			}
			if gotCredited := f.topups.creditCalls == 1 && f.topups.creditedID == f.topup.ID; gotCredited != tt.wantCredited {
				t.Errorf("CreditTopup called on the top-up = %v, want %v", gotCredited, tt.wantCredited)
			}
			if f.markedCalls() != 1 {
				t.Errorf("status changed %d times, want 1", f.markedCalls())
			}
		})
	}
}

// Body diteruskan apa adanya ke VerifyNotification, dan order ID untuk database serta status
// API diambil dari notifikasi yang sudah terverifikasi.
func TestHandleNotification_UsesVerifiedOrderID(t *testing.T) {
	f := newNotificationFixture(domain.TopupPending, domain.PaymentExpired, "expire")

	if _, err := f.service().HandleNotification(t.Context(), []byte(notificationBody)); err != nil {
		t.Fatalf("HandleNotification: %v", err)
	}
	if f.gateway.verifiedBody != notificationBody {
		t.Errorf("verified body = %q, want %q", f.gateway.verifiedBody, notificationBody)
	}
	if f.topups.gotOrderID != f.topup.OrderID || f.gateway.statusOrderID != f.topup.OrderID {
		t.Errorf("order looked up = %q, status asked for %q, want %q",
			f.topups.gotOrderID, f.gateway.statusOrderID, f.topup.OrderID)
	}
}

// Status yang sudah sama dengan baris (notifikasi ganda) dan pembayaran yang masih pending tidak
// mengubah apa pun, dan bukan error: menjawab gagal hanya membuat gateway mengirim ulang.
func TestHandleNotification_NothingToChange(t *testing.T) {
	tests := []struct {
		name        string
		topupStatus domain.TopupStatus
		outcome     domain.PaymentOutcome
	}{
		{"still pending", domain.TopupPending, domain.PaymentPending},
		{"expired again", domain.TopupExpired, domain.PaymentExpired},
		{"failed again", domain.TopupFailed, domain.PaymentFailed},
		// Sudah paid: tidak boleh mencoba kredit lagi.
		{"paid again", domain.TopupPaid, domain.PaymentPaid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newNotificationFixture(tt.topupStatus, tt.outcome, string(tt.outcome))

			got, err := f.service().HandleNotification(t.Context(), []byte(notificationBody))
			if err != nil {
				t.Fatalf("HandleNotification: %v", err)
			}
			if got.Applied {
				t.Error("Applied = true, want false")
			}
			if f.markedCalls() != 0 {
				t.Errorf("status changed %d times, want 0", f.markedCalls())
			}
		})
	}
}

// Uang sudah dibayar tapi saldo akan melewati MaxMoney: repository membatalkan semuanya, dan ini
// anomali (mengulang tidak membuatnya muat), bukan kesalahan server.
func TestHandleNotification_PaidOverBalanceLimit(t *testing.T) {
	f := newNotificationFixture(domain.TopupPending, domain.PaymentPaid, "settlement")
	f.topups.creditErr = domain.ErrBalanceLimitExceeded

	got, err := f.service().HandleNotification(t.Context(), []byte(notificationBody))
	if !errors.Is(err, ErrPaymentAnomaly) || !errors.Is(err, domain.ErrBalanceLimitExceeded) {
		t.Fatalf("err = %v, want both %v and %v", err, ErrPaymentAnomaly, domain.ErrBalanceLimitExceeded)
	}
	if !strings.Contains(err.Error(), f.topup.OrderID) {
		t.Errorf("err = %q, want the order ID", err)
	}
	if got.Applied {
		t.Error("Applied = true, want false")
	}
}

// Anomali: tidak ada yang diubah, dan error-nya cukup jelas untuk diperiksa dari log.
func TestHandleNotification_Anomalies(t *testing.T) {
	tests := []struct {
		name          string
		topupStatus   domain.TopupStatus
		outcome       domain.PaymentOutcome
		gatewayStatus string
		amount        domain.Money
		wantDetail    string
	}{
		{"refund", domain.TopupPending, domain.PaymentUnhandled, "refund", 5_000_000, `gateway status "refund"`},
		{"refund after paid", domain.TopupPaid, domain.PaymentUnhandled, "refund", 5_000_000, `gateway status "refund"`},
		{"amount differs", domain.TopupPending, domain.PaymentExpired, "expire", 1_000_000, "amount is 10000.00 at gateway, 50000.00 in top-up"},
		// Uang masuk untuk top-up yang sudah ditutup: wajib terlihat, bukan diabaikan.
		{"paid after expired", domain.TopupExpired, domain.PaymentPaid, "settlement", 5_000_000, `is expired, gateway status "settlement"`},
		{"paid after failed", domain.TopupFailed, domain.PaymentPaid, "settlement", 5_000_000, `is failed, gateway status "settlement"`},
		{"expired after paid", domain.TopupPaid, domain.PaymentExpired, "expire", 5_000_000, `is paid, gateway status "expire"`},
		{"pending after expired", domain.TopupExpired, domain.PaymentPending, "pending", 5_000_000, `is expired, gateway status "pending"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newNotificationFixture(tt.topupStatus, tt.outcome, tt.gatewayStatus)
			f.gateway.status.Amount = tt.amount

			got, err := f.service().HandleNotification(t.Context(), []byte(notificationBody))
			if !errors.Is(err, ErrPaymentAnomaly) {
				t.Fatalf("err = %v, want %v", err, ErrPaymentAnomaly)
			}
			if !strings.Contains(err.Error(), tt.wantDetail) || !strings.Contains(err.Error(), f.topup.OrderID) {
				t.Errorf("err = %q, want order ID and %q", err, tt.wantDetail)
			}
			if got.Applied || f.markedCalls() != 0 {
				t.Errorf("Applied = %v, status changed %d times; want nothing changed", got.Applied, f.markedCalls())
			}
			// Topup dan Status tetap diisi supaya handler bisa mencatatnya.
			if got.Topup != f.topup || got.Status != f.gateway.status {
				t.Errorf("result = %+v, want top-up and gateway status filled", got)
			}
		})
	}
}

// Penolakan sebelum status API: notifikasi palsu dan order tak dikenal tidak membuat PayWaySim
// memanggil Midtrans, dan notifikasi palsu tidak menyentuh database.
func TestHandleNotification_RejectedEarly(t *testing.T) {
	errDB := errors.New("connection refused")
	tests := []struct {
		name       string
		edit       func(*topupFixture)
		want       error
		wantLookup bool
	}{
		{"invalid body", func(f *topupFixture) { f.gateway.verifyErr = domain.ErrInvalidNotification }, domain.ErrInvalidNotification, false},
		{"bad signature", func(f *topupFixture) { f.gateway.verifyErr = domain.ErrInvalidNotificationSignature }, domain.ErrInvalidNotificationSignature, false},
		{"unknown order", func(f *topupFixture) { f.topups.byOrder = nil }, domain.ErrTopupNotFound, true},
		{"database down", func(f *topupFixture) { f.topups.getErr = errDB }, errDB, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newNotificationFixture(domain.TopupPending, domain.PaymentExpired, "expire")
			tt.edit(&f)

			_, err := f.service().HandleNotification(t.Context(), []byte(notificationBody))
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if looked := f.topups.gotOrderID != ""; looked != tt.wantLookup {
				t.Errorf("database looked up = %v, want %v", looked, tt.wantLookup)
			}
			if f.gateway.statusCalls != 0 || f.markedCalls() != 0 {
				t.Errorf("status API called %d times, status changed %d times; want 0 and 0",
					f.gateway.statusCalls, f.markedCalls())
			}
		})
	}
}

// Status API gagal atau tidak mengenal order: error diteruskan (handler menjawab non-2xx, jadi
// Midtrans mengirim ulang), dan tidak ada yang diubah.
func TestHandleNotification_StatusUnavailable(t *testing.T) {
	for _, statusErr := range []error{domain.ErrPaymentGatewayUnavailable, domain.ErrPaymentNotFound} {
		t.Run(statusErr.Error(), func(t *testing.T) {
			f := newNotificationFixture(domain.TopupPending, domain.PaymentExpired, "expire")
			f.gateway.statusErr = statusErr

			got, err := f.service().HandleNotification(t.Context(), []byte(notificationBody))
			if !errors.Is(err, statusErr) {
				t.Fatalf("err = %v, want %v", err, statusErr)
			}
			// Topup tetap diisi: error gateway tidak menyebut order, jadi handler mencatatnya dari sini.
			if got.Topup != f.topup {
				t.Errorf("result top-up = %+v, want %+v", got.Topup, f.topup)
			}
			if f.markedCalls() != 0 {
				t.Errorf("status changed %d times, want 0", f.markedCalls())
			}
		})
	}
}

// Dua notifikasi bersamaan: keduanya membaca pending, tapi hanya satu UPDATE yang berhasil. Yang
// kalah mendapat ErrTopupNotPending; status final sudah tercatat, jadi bukan kegagalan.
// Untuk paid, yang kalah menunggu lock baris topups lalu melihat status paid: saldo sudah dikredit
// sekali oleh pemenangnya.
func TestHandleNotification_LostRace(t *testing.T) {
	tests := []struct {
		name    string
		outcome domain.PaymentOutcome
		lose    func(*fakeTopups)
	}{
		{"expire", domain.PaymentExpired, func(f *fakeTopups) { f.expireErr = domain.ErrTopupNotPending }},
		{"settlement", domain.PaymentPaid, func(f *fakeTopups) { f.creditErr = domain.ErrTopupNotPending }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newNotificationFixture(domain.TopupPending, tt.outcome, tt.name)
			tt.lose(f.topups)

			got, err := f.service().HandleNotification(t.Context(), []byte(notificationBody))
			if err != nil {
				t.Fatalf("HandleNotification: %v", err)
			}
			if got.Applied {
				t.Error("Applied = true, want false: another notification changed the top-up")
			}
		})
	}
}

func TestHandleNotification_MarkFails(t *testing.T) {
	errDB := errors.New("connection refused")
	f := newNotificationFixture(domain.TopupPending, domain.PaymentFailed, "cancel")
	f.topups.markErr = errDB

	got, err := f.service().HandleNotification(t.Context(), []byte(notificationBody))
	if !errors.Is(err, errDB) {
		t.Fatalf("err = %v, want %v", err, errDB)
	}
	if got.Applied {
		t.Error("Applied = true, want false")
	}
}
