# Load & Concurrency Test PayWaySim (T4.3)

Bukti bahwa saldo tetap konsisten saat puluhan sampai ratusan request uang datang bersamaan (Definition of Done PRD: "50–100 concurrent transfer/refund request, saldo akhir terbukti konsisten").

## Cara Menjalankan

Dari `backend/`, Docker harus menyala:

```bash
go test -race -tags=integration -count=1 -run 'TestLoad_' -v ./internal/handler/http/
```

Test ini ikut berjalan di `make test-integration` dan job CI `integration`. Kodenya: `backend/internal/handler/http/load_integration_test.go`.

## Apa yang Diuji

Request dikirim lewat router lengkap yang sama dengan `main.go`: `Auth` → `RequireRole` → rate limit (limiter Redis asli, jatah production) → `Idempotency` (Redis asli) → handler → usecase → repository → PostgreSQL 18 asli (testcontainers). Data awal (user, merchant, invoice yang sudah dibayar) disiapkan lewat router kedua tanpa rate limit, di database dan Redis yang sama. Semua uang masuk lewat top-up simulasi, jadi setiap rupiah tercatat di ledger sejak awal.

Semua goroutine menunggu satu aba-aba lalu berangkat bersamaan. Isi request memakai seed acak tetap (`loadSeed`), jadi isinya sama di setiap run; yang berubah hanya urutan goroutine mendapat gembok.

| Skenario | Beban | Jawaban yang sah |
|---|---|---|
| `TestLoad_ConcurrentTransfers` 1 | 50 user, 100 transfer bersamaan. Setiap pasangan tetangga saling mengirim (A → B dan B → A), pola klasik deadlock. 20 transfer sengaja melebihi saldo tertinggi yang mungkin | `201`, `422 INSUFFICIENT_BALANCE` (minimal 20) |
| `TestLoad_ConcurrentTransfers` 2 | 100 request yang sama diulang bersamaan dengan Idempotency-Key yang sama | Semua diputar ulang (`Idempotent-Replayed: true`), status dan body sama persis dengan jawaban pertama, saldo tidak berubah |
| `TestLoad_ConcurrentRefundsAndTransfers` | 4 merchant × 25 invoice dibayar 10 user. Bersamaan: 100 refund (dashboard), 8 refund kedua untuk invoice yang sama dengan key lain (Payment API), dan 50 transfer antar pembayar. Refund mengunci invoice → wallet → merchant, transfer mengunci dua wallet; keduanya berebut wallet pembayar | Refund `201` atau `409 PAYMENT_ALREADY_REFUNDED`; transfer `201` atau `422 INSUFFICIENT_BALANCE` |
| `TestLoad_RateLimitedBurst` | Satu user, 30 transfer bersamaan dengan key berbeda (jatah `transfer-user` 20 per menit) | `201` (20, ditambah satu per 3 detik waktu berjalan) atau `429 RATE_LIMITED` + `Retry-After` |

Setelah setiap gelombang, test memeriksa:

1. Tidak ada jawaban di luar daftar di atas (tidak ada `500`, deadlock, atau kode tak terduga).
2. Saldo setiap wallet sama dengan yang dijanjikan jawaban HTTP: hanya `201` yang memindahkan uang, `422`/`409`/`429` tidak.
3. Saldo setiap wallet dan merchant dijelaskan penuh oleh ledger-nya (jumlah kredit − debit, arah dari `TransactionType.IsCredit`).
4. Total saldo seluruh wallet + merchant = total top-up: uang tidak tercipta atau hilang.
5. Jumlah baris ledger cocok dengan jumlah `201` (`transfer_out` = `transfer_in`; satu `refund_in` per invoice).
6. Refund: setiap invoice tepat satu refund `succeeded`, status `refunded`, satu event `refund.succeeded` di outbox, saldo merchant kembali `0.00`.
7. Burst: request yang ditolak `429` tidak meninggalkan catatan idempotency di Redis (rate limit diperiksa sebelum `Idempotency`).

## Hasil

Mesin lokal 4 core, Docker 29.6, Go 1.27.3, `-race`, 4 run berturut-turut (2026-12-09). Semua run lolos semua pemeriksaan.

| Gelombang | Request | Hasil | Waktu gelombang | Latensi p50 / p95 |
|---|---|---|---|---|
| Transfer serentak | 100 | `201` ×79–80, `422` ×20–21 | 434–597 ms | 259–349 / 404–519 ms |
| Ulang dengan key sama | 100 | `201 replayed` ×79–80, `422` (diputar ulang) ×20–21 | 44–55 ms | 29–37 / 35–45 ms |
| Refund + transfer serentak | 158 | refund `201` ×100 + `409` ×8; transfer `201` ×50 | 1,2–2,0 s | refund 841–1.591 / 1.159–1.948 ms; transfer 247–467 / 363–603 ms |
| Burst satu user | 30 | `201` ×20, `429` ×10 | 228–345 ms | 103–173 / 221–337 ms |

`422` kadang 21, bukan 20: selain 20 transfer yang pasti gagal, satu transfer biasa bisa kehabisan saldo bila kiriman masuknya belum tiba. Itu urutan yang sah, dan pemeriksaan saldo tetap lolos karena dihitung dari jawaban yang benar-benar terjadi.

Angka latensi hanya gambaran: race detector memperlambat kode beberapa kali lipat, request lewat `httptest` (tanpa jaringan), dan PostgreSQL, Redis, serta test berbagi satu mesin. Ini uji kebenaran di bawah konkurensi, bukan benchmark throughput. Gelombang ulang jauh lebih cepat karena dijawab dari Redis tanpa menyentuh PostgreSQL. Refund lebih lambat dari transfer karena 25 refund satu merchant mengantre di gembok baris merchant yang sama.

## Bukti Test Menangkap Bug (Uji Mutasi)

Dijalankan di salinan folder di scratchpad, bukan di kode asli:

| Mutasi | Akibat yang tertangkap |
|---|---|
| Urutan gembok UUID di transfer dibuang | Deadlock: 1 transfer dijawab `500`; diproses lagi saat diulang dengan key sama (catatan idempotency dilepas setelah 500), sehingga saldo berbeda dari jawaban pertama |
| `FOR NO KEY UPDATE` di `LockWalletByID` dibuang | Lost update: 8 wallet saldonya tidak lagi dijelaskan ledger, dan total saldo Rp4.751.072,10 lebih besar dari total top-up (uang tercipta) |
| `FOR NO KEY UPDATE` di `LockPaymentRequestByID` dibuang | Dua refund untuk invoice yang sama tidak lagi mengantre: satu dijawab `500`, bukan `409 PAYMENT_ALREADY_REFUNDED` |

## Batasan

- Satu proses API. Beberapa instance API di belakang load balancer tetap berbagi gembok PostgreSQL dan Redis yang sama, jadi jaminannya sama, tetapi belum diuji di sini.
- Tanpa angka throughput (request per detik di jaringan sungguhan). Bila dibutuhkan setelah deploy (T4.6), tambah load test terpisah (mis. k6) ke stack Docker dengan jatah rate limit khusus lingkungan uji.
- Top-up Midtrans dan pembayaran invoice tidak ikut gelombang beban; konkurensinya sudah diuji di integration test repository (notifikasi kembar, checkout bersamaan dengan refund).
