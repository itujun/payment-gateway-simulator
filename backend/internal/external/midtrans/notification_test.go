package midtrans

import (
	"errors"
	"strings"
	"testing"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// Signature di file ini dihitung di luar Go dengan sha512sum, supaya test tidak sekadar
// mencocokkan kode dengan dirinya sendiri:
//
//	printf '%s' "<order_id><status_code><gross_amount><server key>" | sha512sum
const (
	notifOrderID = "0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f"

	// order_id + "200" + "50000.00" + testServerKey.
	validSignature = "3f176a67ba569db4546fdc5824f3c528177b59ed2e225b58e97a229b5fbca37b" +
		"1239b85f118ab86d30b0b6bea7cf5beda4797e5b92eabb320fd2fb28f933837b"
	// Sama, tetapi gross_amount "50000" (tanpa ".00").
	wholeAmountSignature = "79dd07ec1be7eaa0a9954ed9fd176cf308e78967f8104c92c763886db7bad209" +
		"2aa2f76bd0c7417f674c0dfb549ed0c423aea26070b2236204603fb5fb717bb0"
	// Sama, tetapi dengan server key lain ("SB-Mid-server-SomeoneElsesKey456").
	otherKeySignature = "61c77fe7cf06b05681129580d503af0c01f784038569cdc5eee1e7a145e688be" +
		"5350bdcab5112e66c0ec379445d5fcfd9cc377e292e3b06c62276a50b5775ad3"
	// Sama, tetapi tanpa server key sama sekali.
	emptyKeySignature = "31acf3a376e17012da96e2272c927afa5b3aba53f65e94f0419e69f05deee65c" +
		"abda71e03ca5875e3038c706162cd7320acf93d65bfc6320364888c64e0e667c"
)

// settlementBody meniru bentuk notifikasi settlement asli di T1.12: semua nilai berupa teks,
// gross_amount bersen ".00", dan banyak field lain yang tidak dibaca VerifyNotification.
func settlementBody(signatureKey string) string {
	return `{
  "transaction_time": "2026-11-28 17:13:40",
  "transaction_status": "settlement",
  "transaction_id": "9aed5972-5b6a-401e-894b-a32c91ed1a3a",
  "status_message": "midtrans payment notification",
  "status_code": "200",
  "signature_key": "` + signatureKey + `",
  "settlement_time": "2026-11-28 17:14:02",
  "payment_type": "bank_transfer",
  "order_id": "` + notifOrderID + `",
  "merchant_id": "G000000000",
  "gross_amount": "50000.00",
  "fraud_status": "accept",
  "currency": "IDR"
}`
}

func newNotificationClient(serverKey string) *Client {
	return New(Config{ServerKey: serverKey})
}

func TestVerifyNotification_Valid(t *testing.T) {
	got, err := newNotificationClient(testServerKey).VerifyNotification([]byte(settlementBody(validSignature)))
	if err != nil {
		t.Fatalf("VerifyNotification() error = %v", err)
	}
	if got.OrderID != notifOrderID {
		t.Errorf("OrderID = %q, want %q", got.OrderID, notifOrderID)
	}
}

func TestVerifyNotification_InvalidSignature(t *testing.T) {
	// Isi dimulai dari notifikasi sah, lalu satu hal diubah.
	valid := settlementBody(validSignature)
	tests := []struct {
		name string
		body string
	}{
		// Signature dihitung dari "50000", padahal body mengirim "50000.00" (pelajaran T1.12).
		{"amount parsed instead of raw text", settlementBody(wholeAmountSignature)},
		{"signed with another server key", settlementBody(otherKeySignature)},
		{"signed without server key", settlementBody(emptyKeySignature)},
		{"order_id changed", strings.Replace(valid, notifOrderID, "0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e90", 1)},
		{"status_code changed", strings.Replace(valid, `"status_code": "200"`, `"status_code": "201"`, 1)},
		{"gross_amount changed", strings.Replace(valid, `"50000.00"`, `"5000000.00"`, 1)},
		// Midtrans mengirim hex huruf kecil; signature tidak dinormalisasi.
		{"uppercase hex", settlementBody(strings.ToUpper(validSignature))},
		{"truncated", settlementBody(validSignature[:127])},
		{"extra character", settlementBody(validSignature + "0")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newNotificationClient(testServerKey).VerifyNotification([]byte(tt.body))
			if !errors.Is(err, domain.ErrInvalidNotificationSignature) {
				t.Fatalf("error = %v, want ErrInvalidNotificationSignature", err)
			}
			assertNoSecrets(t, err)
		})
	}
}

func TestVerifyNotification_Malformed(t *testing.T) {
	valid := settlementBody(validSignature)
	tests := []struct {
		name string
		body string
	}{
		{"empty body", ""},
		{"not JSON", "order_id=" + notifOrderID},
		{"JSON array", `[]`},
		{"JSON null", `null`},
		{"trailing data", valid + `{}`},
		// Nominal sebagai angka tidak bisa diverifikasi: teks aslinya sudah hilang.
		{"gross_amount as number", strings.Replace(valid, `"50000.00"`, `50000.00`, 1)},
		{"status_code as number", strings.Replace(valid, `"status_code": "200"`, `"status_code": 200`, 1)},
		{"missing order_id", strings.Replace(valid, `"order_id"`, `"order"`, 1)},
		{"missing status_code", strings.Replace(valid, `"status_code"`, `"code"`, 1)},
		{"missing gross_amount", strings.Replace(valid, `"gross_amount"`, `"amount"`, 1)},
		{"missing signature_key", strings.Replace(valid, `"signature_key"`, `"signature"`, 1)},
		{"empty signature_key", settlementBody("")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newNotificationClient(testServerKey).VerifyNotification([]byte(tt.body))
			if !errors.Is(err, domain.ErrInvalidNotification) {
				t.Fatalf("error = %v, want ErrInvalidNotification", err)
			}
			if errors.Is(err, domain.ErrInvalidNotificationSignature) {
				t.Errorf("error = %v, must not be a signature error", err)
			}
			assertNoSecrets(t, err)
		})
	}
}

func TestVerifyNotification_MissingFieldsAreNamed(t *testing.T) {
	_, err := newNotificationClient(testServerKey).VerifyNotification([]byte(`{"order_id":"x"}`))
	want := "missing status_code, gross_amount, signature_key"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error = %v, want it to contain %q", err, want)
	}
}

// Tanpa server key, signature bisa dihitung siapa pun dari isi notifikasi itu sendiri.
func TestVerifyNotification_RequiresServerKey(t *testing.T) {
	_, err := newNotificationClient("").VerifyNotification([]byte(settlementBody(emptyKeySignature)))
	if err == nil {
		t.Fatal("VerifyNotification() without server key accepted the notification")
	}
	if errors.Is(err, domain.ErrInvalidNotification) || errors.Is(err, domain.ErrInvalidNotificationSignature) {
		t.Errorf("error = %v, want a configuration error, not a client error", err)
	}
}

// assertNoSecrets memastikan server key dan signature (yang dikirim maupun yang benar) tidak
// ikut pesan error, karena pesan error masuk ke log.
func assertNoSecrets(t *testing.T, err error) {
	t.Helper()
	for _, secret := range []string{testServerKey, validSignature, validSignature[:32]} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error %q leaks a secret", err)
		}
	}
}
