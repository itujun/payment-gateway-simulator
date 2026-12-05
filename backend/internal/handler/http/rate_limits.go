package httphandler

import (
	"time"

	"github.com/itujun/payment-gateway-simulator/backend/internal/ratelimit"
)

// Jatah rate limit per route. Nama rule menjadi bagian key Redis, jadi route yang memakai
// rule yang sama berbagi jatah (mis. kedua route register).
// Burst sama dengan Limit: subjek baru bisa mendapat hampir 2× Limit di periode pertama,
// lalu stabil di Limit per Period. Angka di bawah sudah memperhitungkan itu.
var (
	// Register menjalankan Argon2id yang sengaja mahal, jadi dibatasi paling ketat.
	ruleRegisterIP = ratelimit.Rule{Name: "register-ip", Limit: 10, Period: time.Hour}
	// Login dibatasi per IP dan per email: penyerang yang berganti-ganti IP tetap
	// dibatasi per akun, dan satu IP tidak bisa mencoba banyak akun sekaligus.
	ruleLoginIP    = ratelimit.Rule{Name: "login-ip", Limit: 20, Period: 15 * time.Minute}
	ruleLoginEmail = ratelimit.Rule{Name: "login-email", Limit: 5, Period: 15 * time.Minute}
	// Refresh dipanggil frontend setiap access token habis (15 menit), jadi jatahnya longgar.
	ruleRefreshIP = ratelimit.Rule{Name: "refresh-ip", Limit: 20, Period: time.Minute}
	// Logout jarang dipanggil, tapi menulis ke database dan tidak butuh login, jadi dihitung per IP.
	// Rule sendiri, supaya jatah refresh yang habis tidak menghalangi logout.
	ruleLogoutIP = ratelimit.Rule{Name: "logout-ip", Limit: 20, Period: time.Minute}
	// Bacaan biasa untuk akun yang login, dihitung per akun, bukan per IP.
	// /me, /wallet, dan /wallet/transactions berbagi jatah ini: ketiganya dipanggil saat halaman
	// wallet dibuka, lalu riwayat dimuat satu halaman per scroll. Bacaan dashboard merchant
	// (/merchant/profile, /merchant/payments, /merchant/refunds) memakai jatah yang sama, dihitung
	// per akun merchant, begitu juga bacaan panel admin (/admin/users, /admin/transactions,
	// /admin/webhooks) per akun admin.
	ruleUserRead = ratelimit.Rule{Name: "user-read", Limit: 60, Period: time.Minute}
	// Transfer mengunci dua baris wallet di database, jadi dibatasi per user (angka sama dengan
	// PaySim). Retry dengan Idempotency-Key yang sama ikut menghabiskan jatah, karena dihitung
	// sebelum catatan idempotency dibaca.
	ruleTransferUser = ratelimit.Rule{Name: "transfer-user", Limit: 20, Period: time.Minute}
	// Top-up simulasi menambah saldo tanpa pembayaran, jadi jatahnya paling ketat di antara
	// route wallet (angka sama dengan PaySim). Ini satu-satunya rem penyalahgunaan, karena
	// saldo hasil top-up simulasi tidak dibatasi.
	ruleTopupSimulatedUser = ratelimit.Rule{Name: "topup-simulated-user", Limit: 10, Period: time.Minute}
	// Top-up Midtrans memanggil API pihak ketiga dan membuat baris top-up di setiap request, tanpa
	// Idempotency-Key. Jatah ketat ini yang membatasi top-up pending yang menumpuk (angka PaySim).
	ruleTopupUser = ratelimit.Rule{Name: "topup-user", Limit: 5, Period: time.Minute}
	// Rotasi API key jarang dibutuhkan (key hilang atau bocor), dan setiap rotasi mematikan key yang
	// sedang dipakai server merchant. Jatah ketat per user ini angka PaySim.
	ruleAPIKeyRotateUser = ratelimit.Rule{Name: "api-key-rotate-user", Limit: 5, Period: time.Hour}
	// Ubah callback default dan baca webhook secret jarang dilakukan (saat integrasi atau pindah
	// server), jadi 30 per jam per akun merchant sudah longgar (angka PaySim untuk callback).
	ruleMerchantSettingsUser = ratelimit.Rule{Name: "merchant-settings-user", Limit: 30, Period: time.Hour}
	// Aksi tulis panel admin (ubah status akun, kirim ulang webhook T2.17e), dihitung per akun admin.
	// 60 per menit cukup untuk admin yang menonaktifkan banyak akun atau mengirim ulang banyak webhook
	// satu per satu (angka PaySim).
	ruleAdminWriteUser = ratelimit.Rule{Name: "admin-write-user", Limit: 60, Period: time.Minute}
	// Create payment request menulis satu baris invoice per request. Dihitung per akun merchant
	// (ByUser), dan dipakai bersama oleh Payment API (API key) dan dashboard (JWT): pindah pintu
	// tidak menambah jatah. Angka PaySim.
	rulePaymentCreateUser = ratelimit.Rule{Name: "payment-create-user", Limit: 60, Period: time.Minute}
	// Checkout mengunci tiga baris (invoice, wallet, merchant) dan memindahkan uang, sama beratnya
	// dengan transfer, jadi jatahnya sama: 20 per menit per user (angka PaySim). Retry dengan
	// Idempotency-Key yang sama ikut menghitung, karena rate limit diperiksa lebih dulu.
	ruleCheckoutUser = ratelimit.Rule{Name: "checkout-user", Limit: 20, Period: time.Minute}
	// Refund mengunci tiga baris dan memindahkan uang seperti checkout, tetapi satu merchant bisa
	// me-refund banyak invoice sekaligus (mis. pesanan batal massal), jadi jatahnya 30 per menit per
	// akun merchant (angka PaySim), dipakai bersama oleh Payment API dan dashboard.
	ruleRefundCreateUser = ratelimit.Rule{Name: "refund-create-user", Limit: 30, Period: time.Minute}
)
