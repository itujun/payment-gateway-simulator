# Catatan sqlc: Menulis Query dan Membaca Hasilnya

Catatan belajar Juna (dibuat di T1.13a). Semua tipe Go di sini dibuktikan dengan `sqlc generate` (sqlc v1.31.1, `sqlc.yaml` proyek ini), bukan dari ingatan. Contoh `Demo...` dijalankan di salinan scratchpad, jadi tidak ada di repo; contoh lain menunjuk ke file asli di `backend/db/queries/`.

## 1. Alur kerja

```
backend/db/queries/*.sql  ──sqlc generate──▶  internal/repository/postgres/sqlcgen/*.go
backend/db/migrations/*.up.sql  (dibaca sqlc untuk mengetahui tabel dan kolom)
```

- Yang ditulis tangan hanya file `.sql`. Folder `sqlcgen` hasil mesin: jangan diedit, di-commit, dan dicek CI lewat `sqlc diff` (merah bila lupa `sqlc generate`).
- sqlc membaca file migration untuk tahu tipe kolom. Jadi migration baru harus ada sebelum query yang memakai tabelnya (alasan T1.13a: migration dulu, baru `topups.sql`).
- PostgreSQL tidak pernah melihat tulisan khusus sqlc (`@nama`, `sqlc.arg`, `sqlc.narg`, `sqlc.embed`). Saat generate, semuanya diganti SQL biasa (`$1`, `$2`, daftar kolom), dan hasilnya tersimpan di konstanta string di file Go, mis. `const createTopup = ...`.

## 2. Baris `-- name:` dan jenis query

```sql
-- name: GetWalletByUserID :one
```

- **`GetWalletByUserID`** menjadi nama fungsi Go persis seperti ditulis. Salah ketik di sini = nama fungsi salah ketik (pelajaran T1.10a: `ListTransactionsByReferencce`).
- Komentar `--` setelah baris `-- name:` ikut menjadi komentar fungsi Go.
- **Jenis** di belakangnya menentukan bentuk nilai kembalian:

| Jenis | Kembalian Go | Arti | Contoh di proyek |
|---|---|---|---|
| `:one` | `(Baris, error)` | Tepat satu baris. 0 baris → `pgx.ErrNoRows` | `GetWalletByUserID`, `CreateTopup` |
| `:many` | `([]Baris, error)` | Nol atau lebih baris. 0 baris → slice kosong, **bukan** error | `ListTransactionsByReference` |
| `:exec` | `error` | Hanya berhasil/gagal | `CreateWallet`, `UpdateWalletBalance` |
| `:execrows` | `(int64, error)` | Jumlah baris yang berubah | `AttachTopupPaymentSession`, `MarkTopupFailed` |

`:execrows` dipakai bila "0 baris berubah" punya arti. Di `topups.sql`, 0 berarti top-up tidak ada atau sudah bukan `pending`, jadi repository mengubahnya menjadi `domain.ErrTopupNotPending`.

## 3. Empat cara menulis parameter

| Tulisan | Arti | Nama field Go diambil dari |
|---|---|---|
| `$1`, `$2` | Parameter SQL biasa, bernomor | Ditebak sqlc dari kolom pasangannya; gagal ditebak → `Column1`, `Column2` |
| `@nama` | Singkatan sqlc untuk `sqlc.arg('nama')` | `nama` |
| `sqlc.arg('nama')` | Parameter bernama, bentuk panjang (`sqlc.arg(nama)` tanpa kutip juga boleh) | `nama` |
| `sqlc.narg('nama')` | Parameter bernama yang **boleh NULL** (n = nullable) | `nama`, selalu pointer |

`@nama` dan `sqlc.arg('nama')` sama persis hasilnya. Proyek ini memakai keduanya: `sqlc.arg` di `transactions.sql` (T1.17a), `@` di `topups.sql` (T1.13a). Nama yang sama dipakai dua kali = parameter yang sama (`$2` dipakai dua kali di SQL hasil generate).

### Kapan sqlc bisa menebak nama?

Bila parameter berpasangan langsung dengan kolom, tanpa cast:

| Query | Field Go |
|---|---|
| `INSERT INTO wallets (user_id) VALUES ($1)` | `userID uuid.UUID` |
| `WHERE id = $1` | `ID uuid.UUID` |
| `SET balance = $2` | `Balance pgtype.Numeric` |

Bila parameter ada di daftar `SELECT` (`INSERT ... SELECT`) atau dibungkus cast (`$1::text`), sqlc tidak tahu kolom pasangannya:

| Query (dibuktikan) | Field Go |
|---|---|
| `UPDATE topups SET redirect_url = $1::text WHERE id = $2` (`DemoCastNoName`) | `Column1 string`, `ID uuid.UUID` |
| `CreateTopup` dengan `$1::uuid`, `$2::numeric` di `SELECT` | `Column1 uuid.UUID`, `Column2 pgtype.Numeric` |
| `AttachTopupPaymentSession` dengan `$1::text`, `$2::text` | `Column1 string`, `Column2 string` |

`Column1`/`Column2` bertipe sama (`string`, `string`) mudah tertukar tanpa protes dari compiler. Itulah alasan `topups.sql` memakai `@snap_token` dan `@redirect_url`.

## 4. Cast (`::tipe`) mengubah tipe Go

Cast = "ubah ke tipe ini" (`$1::text` sama dengan `CAST($1 AS text)`). Bagi sqlc, cast juga menentukan tipe Go parameter. Kolom `topups.redirect_url` boleh NULL:

| Query (dibuktikan) | Field Go | Kenapa |
|---|---|---|
| `SET redirect_url = $1` (`DemoNoCastNullable`) | `RedirectURL *string` | Ikut kolom: boleh NULL → pointer |
| `SET redirect_url = @redirect_url` (`DemoAtNoCast`) | `RedirectURL *string` | Sama, hanya namanya ditentukan sendiri |
| `SET redirect_url = @redirect_url::text` (`DemoAt`) | `RedirectURL string` | Cast `text` (bukan nullable) → nilai biasa, wajib ada |

Di proyek ini, kolom nullable menjadi pointer karena `emit_pointers_for_null_types: true` di `sqlc.yaml` (sama dengan `*string` di domain).

Kombinasi yang dipakai `topups.sql`: cast `::text` supaya Go mewajibkan nilai (sesi Snap selalu punya token dan URL), dan `@nama` supaya nama field tidak hilang karena cast.

Cast juga wajib bila PostgreSQL tidak bisa menebak tipe parameter sendiri, mis. `sqlc.narg('types')::text[] IS NULL` di `transactions.sql`. Tanpa cast: `could not determine data type of parameter` (T1.17a).

## 5. `sqlc.arg` vs `sqlc.narg` dan jebakan `IS NULL`

Pertanyaan penentunya: **apakah "tidak ada nilai" punya arti?** Untuk filter opsional ("tanpa filter status"), jawabannya ya, jadi pakai `sqlc.narg`.

| Query (dibuktikan) | Field Go | Bisa NULL dari Go? |
|---|---|---|
| `sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status')::text` (`DemoNarg`) | `Status *string` | Ya: `nil` → NULL → filter dimatikan |
| `sqlc.arg('status')::text IS NULL OR status = sqlc.arg('status')::text` (`DemoArgNullCheck`) | `status string` | **Tidak**: `""` dikirim sebagai teks kosong, bukan NULL |

Baris kedua adalah jebakan. Query-nya terlihat punya filter opsional, tapi dari Go `IS NULL` tidak pernah benar, sehingga `""` mencari status kosong dan hasilnya selalu nol baris. Setiap `... IS NULL OR ...` di query wajib memakai `sqlc.narg`.

Contoh asli: semua filter di `ListWalletTransactions` (`transactions.sql`) memakai `sqlc.narg` + `COALESCE` atau `IS NULL OR`.

## 6. Bentuk parameter dan hasil di Go

**Parameter:**
- Satu parameter → langsung jadi argumen fungsi: `MarkTopupFailed(ctx, id uuid.UUID)`, `DemoArgNullCheck(ctx, status string)`.
- Dua parameter atau lebih → satu struct `NamaQueryParams`: `CreateTopup(ctx, sqlcgen.CreateTopupParams{WalletID: ..., Amount: ...})`.

**Hasil:**

| Query mengembalikan | Tipe Go | Contoh |
|---|---|---|
| Semua kolom satu tabel (`SELECT *`, `RETURNING *`) | Model tabel di `models.go` (`Topup`, `Wallet`, `Transaction`) | `CreateTopup` → `Topup` |
| Sebagian kolom | Struct baru `NamaQueryRow` | `DemoReturnSome` → `DemoReturnSomeRow{ID, OrderID}` |
| Satu kolom saja | Tipe kolom itu langsung | `GetWalletIDByUserID` → `uuid.UUID` |
| `sqlc.embed(w)` + kolom lain | `Row` berisi model utuh + kolom tambahan | `GetWalletByUserID` → `row.Wallet` + `row.IsActive` |

`sqlc.embed(w)` (T1.9a) = model `Wallet` dikirim dalam kardus aslinya, jadi `toDomainWallet(row.Wallet)` bisa dipakai ulang oleh semua query wallet.

## 7. Tipe kolom → tipe Go di proyek ini

| Kolom PostgreSQL | Tipe Go | Sumber |
|---|---|---|
| `UUID NOT NULL` | `uuid.UUID` | override `sqlc.yaml` |
| `UUID` (nullable) | `*uuid.UUID` | override `sqlc.yaml` |
| `TIMESTAMPTZ NOT NULL` | `time.Time` | override `sqlc.yaml` |
| `TIMESTAMPTZ` (nullable) | `*time.Time` | override `sqlc.yaml` |
| `TEXT NOT NULL` | `string` | bawaan |
| `TEXT` (nullable) | `*string` | `emit_pointers_for_null_types` |
| `NUMERIC(19,2)` | `pgtype.Numeric` | bawaan pgx; diubah ke `domain.Money` di repository (`moneyFromNumeric`) |
| `BOOLEAN` | `bool` | bawaan |

## 8. Aturan memilih

1. Parameter berpasangan langsung dengan kolom, tanpa cast → `$1` cukup.
2. Parameter dibungkus cast, ada di daftar `SELECT`, atau dipakai di beberapa tempat → `@nama` (atau `sqlc.arg('nama')`).
3. "Tidak ada nilai" punya arti (filter opsional, `IS NULL OR`, `COALESCE`) → `sqlc.narg('nama')` + cast.
4. Ingin Go mewajibkan nilai padahal kolomnya nullable → cast ke tipe biasa (`::text`) + `@nama`.
5. Setelah mengubah `.sql`, jalankan `sqlc generate`, lalu baca struct `...Params` yang dihasilkan. Bila ada `Column1`, beri nama parameternya.
