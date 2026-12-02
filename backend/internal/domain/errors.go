package domain

import "errors"

// ErrEmailAlreadyExists berarti email sudah dipakai akun lain.
var ErrEmailAlreadyExists = errors.New("email already exists")

// ErrUserNotFound berarti tidak ada akun dengan kunci pencarian tersebut.
var ErrUserNotFound = errors.New("user not found")

// ErrUserInactive berarti akun sudah dinonaktifkan.
var ErrUserInactive = errors.New("user inactive")

// ErrAdminAccountProtected berarti status akun admin tidak boleh diubah lewat panel admin,
// termasuk akun admin milik pemanggil sendiri.
var ErrAdminAccountProtected = errors.New("admin account protected")

// ErrWalletNotFound berarti tidak ada wallet milik akun tersebut.
var ErrWalletNotFound = errors.New("wallet not found")

// ErrMerchantNotFound berarti tidak ada merchant dengan kunci pencarian tersebut.
var ErrMerchantNotFound = errors.New("merchant not found")

// ErrPaymentRequestNotFound berarti tidak ada payment request (invoice) dengan ID tersebut.
var ErrPaymentRequestNotFound = errors.New("payment request not found")

// ErrPaymentRequestAlreadyPaid berarti invoice sudah dibayar (atau sudah di-refund) oleh user
// lain, jadi tidak bisa dibayar lagi.
var ErrPaymentRequestAlreadyPaid = errors.New("payment request already paid")

// ErrPaymentRequestExpired berarti batas bayar invoice sudah lewat (lihat PaymentRequest.IsExpired).
var ErrPaymentRequestExpired = errors.New("payment request expired")

// ErrPaymentRequestNotRefundable berarti invoice belum pernah dibayar (pending atau expired), jadi
// tidak ada dana yang bisa dikembalikan.
var ErrPaymentRequestNotRefundable = errors.New("payment request not refundable")

// ErrPaymentRequestAlreadyRefunded berarti invoice sudah di-refund. Refund selalu penuh, jadi
// hanya bisa sekali.
var ErrPaymentRequestAlreadyRefunded = errors.New("payment request already refunded")

// ErrMerchantInactive berarti akun pemilik merchant sudah dinonaktifkan, jadi merchant itu tidak
// bisa menerima pembayaran maupun memproses refund.
var ErrMerchantInactive = errors.New("merchant inactive")

// ErrInvalidMoney berarti teks bukan nominal rupiah yang sah (lihat ParseMoney).
var ErrInvalidMoney = errors.New("invalid money format")

// ErrInvalidAmount berarti nominal pergerakan saldo tidak lebih dari nol.
var ErrInvalidAmount = errors.New("amount must be positive")

// ErrInvalidTopupAmount berarti nominal top-up bukan rupiah utuh, atau di luar batas top-up
// (Rp10.000 sampai Rp10.000.000).
var ErrInvalidTopupAmount = errors.New("top-up amount must be whole rupiah within limits")

// ErrInsufficientBalance berarti saldo tidak cukup untuk dikurangi sebesar nominal.
var ErrInsufficientBalance = errors.New("insufficient balance")

// ErrBalanceLimitExceeded berarti saldo akan melewati MaxMoney bila ditambah.
var ErrBalanceLimitExceeded = errors.New("balance limit exceeded")

// ErrSelfTransfer berarti wallet tujuan transfer adalah wallet pengirim sendiri.
var ErrSelfTransfer = errors.New("cannot transfer to own wallet")

// ErrRecipientNotFound berarti wallet tujuan tidak ada atau pemiliknya nonaktif.
// Keduanya sengaja satu error, supaya pengirim tidak bisa menebak status akun orang lain.
var ErrRecipientNotFound = errors.New("recipient not found")

// ErrReferenceReused berarti reference ID sudah tercatat untuk operasi dengan isi berbeda.
var ErrReferenceReused = errors.New("reference already used")

// ErrTopupNotFound berarti tidak ada top-up dengan order ID tersebut.
var ErrTopupNotFound = errors.New("top-up not found")

// ErrTopupNotPending berarti top-up tidak ada, atau statusnya sudah bukan pending sehingga
// tidak bisa diubah lagi.
var ErrTopupNotPending = errors.New("top-up not pending")

// ErrPaymentGatewayUnavailable berarti gateway pembayaran (Midtrans) gagal membuat sesi
// pembayaran atau menjawab status pembayaran: tidak menjawab tepat waktu, menolak permintaan,
// atau membalas dengan response rusak.
var ErrPaymentGatewayUnavailable = errors.New("payment gateway unavailable")

// ErrPaymentNotFound berarti gateway tidak mengenal pembayaran dengan order ID tersebut, mis.
// halaman pembayaran Snap sudah dibuat tetapi belum pernah dipakai memilih metode bayar.
var ErrPaymentNotFound = errors.New("payment not found at gateway")

// ErrInvalidNotification berarti body notifikasi gateway bukan JSON yang sah, atau field yang
// dibutuhkan untuk verifikasi tidak ada atau bukan teks.
var ErrInvalidNotification = errors.New("invalid payment notification")

// ErrInvalidNotificationSignature berarti signature notifikasi tidak cocok, jadi notifikasi itu
// bukan dari gateway atau isinya sudah diubah.
var ErrInvalidNotificationSignature = errors.New("invalid payment notification signature")

// ErrRefreshTokenNotFound berarti refresh token tidak dikenal atau sudah kedaluwarsa.
var ErrRefreshTokenNotFound = errors.New("refresh token not found")

// ErrRefreshTokenReused berarti refresh token yang sudah dicabut dipakai lagi.
// Pemilik asli tidak pernah melakukan ini, jadi token itu kemungkinan besar dicuri.
var ErrRefreshTokenReused = errors.New("refresh token reused")

// ErrInvalidTransactionType berarti filter riwayat memuat jenis transaksi yang tidak dikenal.
var ErrInvalidTransactionType = errors.New("invalid transaction type")

// ErrInvalidTimeRange berarti batas waktu riwayat bukan timestamp RFC3339, atau from tidak sebelum to.
var ErrInvalidTimeRange = errors.New("invalid time range")

// ErrInvalidPageLimit berarti jumlah baris per halaman bukan bilangan bulat dalam batas yang diizinkan.
var ErrInvalidPageLimit = errors.New("invalid page limit")

// ErrInvalidCursor berarti cursor halaman rusak atau bukan buatan server.
var ErrInvalidCursor = errors.New("invalid cursor")
