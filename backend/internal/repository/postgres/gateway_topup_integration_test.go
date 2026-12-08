//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Kecocokan TopupRepository dengan interface domain dikunci di sini juga, supaya method baru yang
// terlewat langsung terlihat di test repository.
var _ domain.TopupRepository = (*postgres.TopupRepository)(nil)

func TestCreateTopup(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewTopupRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 5_050) // Rp50,50

	got, err := repo.CreateTopup(t.Context(), budi.ID, 5_000_000) // Rp50.000,00
	if err != nil {
		t.Fatalf("CreateTopup: %v", err)
	}
	if got.ID.Version() != 7 {
		t.Errorf("ID version = %d, want UUIDv7", got.ID.Version())
	}
	if got.OrderID != got.ID.String() {
		t.Errorf("OrderID = %q, want the row ID %q", got.OrderID, got.ID)
	}
	if got.WalletID != budi.ID || got.Amount != 5_000_000 || got.Status != domain.TopupPending {
		t.Errorf("topup = %+v, want pending Rp50.000,00 for Budi's wallet", got)
	}
	if got.SnapToken != nil || got.RedirectURL != nil || got.PaidAt != nil {
		t.Errorf("snap token, redirect URL, paid at = %v, %v, %v; want all nil", got.SnapToken, got.RedirectURL, got.PaidAt)
	}
	if !got.UpdatedAt.Equal(got.CreatedAt) {
		t.Errorf("UpdatedAt = %v, want CreatedAt %v", got.UpdatedAt, got.CreatedAt)
	}
	assertUTC(t, got.CreatedAt, got.UpdatedAt)

	// Membuat top-up tidak menyentuh saldo maupun ledger: saldo baru bertambah setelah dibayar.
	assertBalance(t, pool, budi.ID, "50.50")
	if n := countRows(t, pool, "transactions"); n != 0 {
		t.Errorf("transactions has %d rows, want 0", n)
	}

	again, err := repo.CreateTopup(t.Context(), budi.ID, 5_000_000)
	if err != nil {
		t.Fatalf("second CreateTopup: %v", err)
	}
	if again.ID == got.ID || again.OrderID == got.OrderID {
		t.Errorf("second topup reused ID %s / order ID %q", again.ID, again.OrderID)
	}
}

func TestCreateTopup_Rejected(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewTopupRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 0)

	tests := []struct {
		name       string
		walletID   uuid.UUID
		amount     domain.Money
		code       string
		constraint string
	}{
		{name: "unknown wallet", walletID: uuid.New(), amount: 1_000_000, code: "23503", constraint: "topups_wallet_id_fkey"},
		{name: "cents", walletID: budi.ID, amount: 1_000_050, code: "23514", constraint: "topups_amount_check"},
		{name: "zero", walletID: budi.ID, amount: 0, code: "23514", constraint: "topups_amount_check"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := repo.CreateTopup(t.Context(), tt.walletID, tt.amount)
			assertPgError(t, err, tt.code, tt.constraint)
			if got != (domain.Topup{}) {
				t.Errorf("topup = %+v, want zero value", got)
			}
		})
	}
	if n := countRows(t, pool, "topups"); n != 0 {
		t.Errorf("topups has %d rows, want 0", n)
	}
}

func TestAttachPaymentSession(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewTopupRepository(pool)
	topup := pendingTopup(t, pool)
	session := domain.PaymentSession{
		Token:       "66e4fa55-fdac-4ef9-91b5-733b97d1b862",
		RedirectURL: "https://app.sandbox.midtrans.com/snap/v4/redirection/66e4fa55-fdac-4ef9-91b5-733b97d1b862",
	}

	if err := repo.AttachPaymentSession(t.Context(), topup.ID, session); err != nil {
		t.Fatalf("AttachPaymentSession: %v", err)
	}

	got := topupRowOf(t, pool, topup.ID)
	if got != (topupRow{status: "pending", snapToken: session.Token, redirectURL: session.RedirectURL}) {
		t.Errorf("row = %+v, want pending with the Snap session", got)
	}
	if !queryBool(t, pool, "SELECT updated_at > created_at FROM topups WHERE id = $1", topup.ID) {
		t.Error("topup updated_at was not set")
	}
}

// Sesi Snap hanya boleh disimpan ke top-up yang masih pending; selain itu tidak ada yang berubah.
func TestAttachPaymentSession_NotPending(t *testing.T) {
	for _, status := range []domain.TopupStatus{domain.TopupPaid, domain.TopupFailed, domain.TopupExpired} {
		t.Run(string(status), func(t *testing.T) {
			pool := testdb.New(t)
			repo := postgres.NewTopupRepository(pool)
			topup := topupWithStatus(t, pool, status)
			before := topupRowOf(t, pool, topup.ID)

			err := repo.AttachPaymentSession(t.Context(), topup.ID, domain.PaymentSession{Token: "token", RedirectURL: "https://example.com"})
			if !errors.Is(err, domain.ErrTopupNotPending) {
				t.Errorf("err = %v, want %v", err, domain.ErrTopupNotPending)
			}
			if got := topupRowOf(t, pool, topup.ID); got != before {
				t.Errorf("row = %+v, want unchanged %+v", got, before)
			}
		})
	}
	t.Run("unknown topup", func(t *testing.T) {
		repo := postgres.NewTopupRepository(testdb.New(t))
		err := repo.AttachPaymentSession(t.Context(), uuid.New(), domain.PaymentSession{Token: "token", RedirectURL: "https://example.com"})
		if !errors.Is(err, domain.ErrTopupNotPending) {
			t.Errorf("err = %v, want %v", err, domain.ErrTopupNotPending)
		}
	})
}

// closingMarks adalah dua cara menutup top-up pending. Keduanya hanya berlaku dari pending.
var closingMarks = []struct {
	name   string
	status domain.TopupStatus
	mark   func(*postgres.TopupRepository) func(context.Context, uuid.UUID) error
}{
	{"MarkTopupFailed", domain.TopupFailed, func(r *postgres.TopupRepository) func(context.Context, uuid.UUID) error { return r.MarkTopupFailed }},
	{"MarkTopupExpired", domain.TopupExpired, func(r *postgres.TopupRepository) func(context.Context, uuid.UUID) error { return r.MarkTopupExpired }},
}

func TestMarkTopupClosed(t *testing.T) {
	for _, m := range closingMarks {
		t.Run(m.name, func(t *testing.T) {
			pool := testdb.New(t)
			mark := m.mark(postgres.NewTopupRepository(pool))
			topup := pendingTopup(t, pool)

			if err := mark(t.Context(), topup.ID); err != nil {
				t.Fatalf("%s: %v", m.name, err)
			}
			if got := topupRowOf(t, pool, topup.ID); got.status != string(m.status) {
				t.Errorf("status = %q, want %q", got.status, m.status)
			}
			if !queryBool(t, pool, "SELECT updated_at > created_at FROM topups WHERE id = $1", topup.ID) {
				t.Error("topup updated_at was not set")
			}

			// Sekali ditutup tetap ditutup: panggilan kedua tidak mengubah apa pun.
			if err := mark(t.Context(), topup.ID); !errors.Is(err, domain.ErrTopupNotPending) {
				t.Errorf("second call err = %v, want %v", err, domain.ErrTopupNotPending)
			}
		})
	}
}

// Status final tidak pernah ditimpa, mis. bila notifikasi sukses sudah tiba lebih dulu.
func TestMarkTopupClosed_NotPending(t *testing.T) {
	finals := []domain.TopupStatus{domain.TopupPaid, domain.TopupFailed, domain.TopupExpired}
	for _, m := range closingMarks {
		for _, status := range finals {
			t.Run(m.name+"/"+string(status), func(t *testing.T) {
				pool := testdb.New(t)
				mark := m.mark(postgres.NewTopupRepository(pool))
				topup := topupWithStatus(t, pool, status)

				if err := mark(t.Context(), topup.ID); !errors.Is(err, domain.ErrTopupNotPending) {
					t.Errorf("err = %v, want %v", err, domain.ErrTopupNotPending)
				}
				if got := topupRowOf(t, pool, topup.ID); got.status != string(status) {
					t.Errorf("status = %q, want %q", got.status, status)
				}
			})
		}
		t.Run(m.name+"/unknown topup", func(t *testing.T) {
			mark := m.mark(postgres.NewTopupRepository(testdb.New(t)))
			if err := mark(t.Context(), uuid.New()); !errors.Is(err, domain.ErrTopupNotPending) {
				t.Errorf("err = %v, want %v", err, domain.ErrTopupNotPending)
			}
		})
	}
}

func TestGetTopupByOrderID(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewTopupRepository(pool)
	created := pendingTopup(t, pool)
	session := domain.PaymentSession{Token: "snap-token", RedirectURL: "https://app.sandbox.midtrans.com/snap/v4/redirection/snap-token"}
	if err := repo.AttachPaymentSession(t.Context(), created.ID, session); err != nil {
		t.Fatalf("AttachPaymentSession: %v", err)
	}

	got, err := repo.GetTopupByOrderID(t.Context(), created.OrderID)
	if err != nil {
		t.Fatalf("GetTopupByOrderID: %v", err)
	}
	if got.ID != created.ID || got.WalletID != created.WalletID || got.Amount != created.Amount ||
		got.Status != domain.TopupPending || !got.CreatedAt.Equal(created.CreatedAt) {
		t.Errorf("got %+v, want the created top-up %+v", got, created)
	}
	if got.SnapToken == nil || *got.SnapToken != session.Token || got.RedirectURL == nil || *got.RedirectURL != session.RedirectURL {
		t.Errorf("payment session = %v, %v; want %+v", got.SnapToken, got.RedirectURL, session)
	}
	if got.CreatedAt.Location() != time.UTC {
		t.Errorf("created_at location = %v, want UTC", got.CreatedAt.Location())
	}
}

// Top-up paid ikut membaca paid_at.
func TestGetTopupByOrderID_Paid(t *testing.T) {
	pool := testdb.New(t)
	paid := topupWithStatus(t, pool, domain.TopupPaid)

	got, err := postgres.NewTopupRepository(pool).GetTopupByOrderID(t.Context(), paid.OrderID)
	if err != nil {
		t.Fatalf("GetTopupByOrderID: %v", err)
	}
	if got.Status != domain.TopupPaid || got.PaidAt == nil {
		t.Errorf("status = %q, paid_at = %v; want paid with a time", got.Status, got.PaidAt)
	}
}

func TestGetTopupByOrderID_NotFound(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewTopupRepository(pool)
	created := pendingTopup(t, pool)

	// Order ID dicocokkan persis: huruf besar dan order karangan tidak menemukan apa pun.
	for _, orderID := range []string{strings.ToUpper(created.OrderID), "t112-smoke-1795868020", ""} {
		if _, err := repo.GetTopupByOrderID(t.Context(), orderID); !errors.Is(err, domain.ErrTopupNotFound) {
			t.Errorf("GetTopupByOrderID(%q) err = %v, want %v", orderID, err, domain.ErrTopupNotFound)
		}
	}
}

// Pemilik wallet membaca top-up-nya sendiri, termasuk paid_at.
func TestGetUserTopup(t *testing.T) {
	pool := testdb.New(t)
	paid := topupWithStatus(t, pool, domain.TopupPaid)
	owner := walletOwner(t, pool, paid.WalletID)

	got, err := postgres.NewTopupRepository(pool).GetUserTopup(t.Context(), owner, paid.ID)
	if err != nil {
		t.Fatalf("GetUserTopup: %v", err)
	}
	if got.ID != paid.ID || got.OrderID != paid.OrderID || got.Amount != paid.Amount ||
		got.Status != domain.TopupPaid || got.PaidAt == nil || !got.CreatedAt.Equal(paid.CreatedAt) {
		t.Errorf("got %+v, want the paid top-up %+v", got, paid)
	}
	if got.CreatedAt.Location() != time.UTC || got.PaidAt.Location() != time.UTC {
		t.Errorf("locations = %v, %v; want UTC", got.CreatedAt.Location(), got.PaidAt.Location())
	}
}

// Top-up milik user lain terbaca sama persis dengan top-up yang tidak ada.
func TestGetUserTopup_NotOwned(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewTopupRepository(pool)
	budis := pendingTopup(t, pool)
	budi := walletOwner(t, pool, budis.WalletID)
	ani := walletOwner(t, pool, walletWithBalance(t, pool, "ani@example.com", 0).ID)

	for name, args := range map[string][2]uuid.UUID{
		"other user":       {ani, budis.ID},
		"unknown topup":    {budi, uuid.New()},
		"user id as topup": {budi, budi},
	} {
		if _, err := repo.GetUserTopup(t.Context(), args[0], args[1]); !errors.Is(err, domain.ErrTopupNotFound) {
			t.Errorf("%s: err = %v, want %v", name, err, domain.ErrTopupNotFound)
		}
	}
}

// walletOwner membaca user pemilik wallet langsung dari tabel.
func walletOwner(t *testing.T, pool *pgxpool.Pool, walletID uuid.UUID) uuid.UUID {
	t.Helper()
	var userID uuid.UUID
	if err := pool.QueryRow(t.Context(), `SELECT user_id FROM wallets WHERE id = $1`, walletID).Scan(&userID); err != nil {
		t.Fatalf("wallet owner: %v", err)
	}
	return userID
}

// Database yang tidak bisa dihubungi tidak boleh menyamar jadi "top-up sudah bukan pending".
func TestTopupRepository_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewTopupRepository(pool)
	pool.Close()

	if _, err := repo.CreateTopup(t.Context(), uuid.New(), 1_000_000); err == nil {
		t.Error("CreateTopup err = nil, want a database error")
	}
	for name, err := range map[string]error{
		"AttachPaymentSession": repo.AttachPaymentSession(t.Context(), uuid.New(), domain.PaymentSession{}),
		"MarkTopupFailed":      repo.MarkTopupFailed(t.Context(), uuid.New()),
		"MarkTopupExpired":     repo.MarkTopupExpired(t.Context(), uuid.New()),
		"CreditTopup":          repo.CreditTopup(t.Context(), uuid.New()),
	} {
		if err == nil || errors.Is(err, domain.ErrTopupNotPending) {
			t.Errorf("%s err = %v, want a database error", name, err)
		}
	}
	if _, err := repo.GetTopupByOrderID(t.Context(), "any"); err == nil || errors.Is(err, domain.ErrTopupNotFound) {
		t.Errorf("GetTopupByOrderID err = %v, want a database error", err)
	}
	if _, err := repo.GetUserTopup(t.Context(), uuid.New(), uuid.New()); err == nil || errors.Is(err, domain.ErrTopupNotFound) {
		t.Errorf("GetUserTopup err = %v, want a database error", err)
	}
}

// Aturan tabel topups yang dijaga database, jadi berlaku walaupun kode aplikasi salah.
// Status diambil dari konstanta domain, jadi CHECK dan domain.TopupStatus tidak bisa diam-diam berbeda.
func TestTopups_Constraints(t *testing.T) {
	pool := testdb.New(t)
	walletID := walletWithBalance(t, pool, "budi@example.com", 0).ID

	// valid adalah baris sah; tiap kasus mengubah satu hal darinya.
	type row struct {
		orderID, amount, status string
		snapToken, redirectURL  *string
		paid                    bool
	}
	valid := func() row {
		return row{orderID: uuid.NewString(), amount: "10000.00", status: string(domain.TopupPending)}
	}
	token := new("token")

	tests := []struct {
		name       string
		edit       func(*row)
		code       string // SQLSTATE; kosong berarti INSERT harus berhasil
		constraint string
	}{
		{name: "pending", edit: func(*row) {}},
		{name: "paid", edit: func(r *row) { r.status, r.paid = string(domain.TopupPaid), true }},
		{name: "failed", edit: func(r *row) { r.status = string(domain.TopupFailed) }},
		{name: "expired", edit: func(r *row) { r.status = string(domain.TopupExpired) }},
		{name: "with payment session", edit: func(r *row) { r.snapToken, r.redirectURL = token, token }},
		{name: "unknown status", edit: func(r *row) { r.status = "success" }, code: "23514", constraint: "topups_status_check"},
		{name: "paid without paid_at", edit: func(r *row) { r.status = string(domain.TopupPaid) }, code: "23514", constraint: "chk_topups_paid_at"},
		{name: "pending with paid_at", edit: func(r *row) { r.paid = true }, code: "23514", constraint: "chk_topups_paid_at"},
		{name: "token without redirect url", edit: func(r *row) { r.snapToken = token }, code: "23514", constraint: "chk_topups_payment_session"},
		{name: "redirect url without token", edit: func(r *row) { r.redirectURL = token }, code: "23514", constraint: "chk_topups_payment_session"},
		{name: "cents", edit: func(r *row) { r.amount = "10000.50" }, code: "23514", constraint: "topups_amount_check"},
		{name: "zero amount", edit: func(r *row) { r.amount = "0" }, code: "23514", constraint: "topups_amount_check"},
		{name: "empty order id", edit: func(r *row) { r.orderID = "" }, code: "23514", constraint: "topups_order_id_check"},
		{name: "order id at Midtrans limit", edit: func(r *row) { r.orderID = strings.Repeat("a", 50) }},
		{name: "order id over Midtrans limit", edit: func(r *row) { r.orderID = strings.Repeat("a", 51) }, code: "23514", constraint: "topups_order_id_check"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := valid()
			tt.edit(&r)
			_, err := pool.Exec(t.Context(), `
				INSERT INTO topups (wallet_id, order_id, amount, status, snap_token, redirect_url, paid_at)
				VALUES ($1, $2, $3::numeric, $4, $5, $6, CASE WHEN $7::bool THEN now() END)`,
				walletID, r.orderID, r.amount, r.status, r.snapToken, r.redirectURL, r.paid)
			assertPgError(t, err, tt.code, tt.constraint)
		})
	}
}

// Midtrans menerima order_id ganda, jadi hanya UNIQUE ini yang mencegah dua top-up berbagi notifikasi.
func TestTopups_UniqueOrderID(t *testing.T) {
	pool := testdb.New(t)
	walletID := walletWithBalance(t, pool, "budi@example.com", 0).ID
	insert := func() error {
		_, err := pool.Exec(t.Context(),
			"INSERT INTO topups (wallet_id, order_id, amount) VALUES ($1, 'order-1', 10000)", walletID)
		return err
	}

	assertPgError(t, insert(), "", "")
	assertPgError(t, insert(), "23505", "topups_order_id_key")
}

// topupRow adalah kolom topups yang bisa diubah repository; NULL dibaca sebagai teks kosong.
type topupRow struct {
	status, snapToken, redirectURL string
}

func topupRowOf(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) topupRow {
	t.Helper()
	var r topupRow
	err := pool.QueryRow(t.Context(), `
		SELECT status, coalesce(snap_token, ''), coalesce(redirect_url, '')
		FROM topups WHERE id = $1`, id).Scan(&r.status, &r.snapToken, &r.redirectURL)
	if err != nil {
		t.Fatalf("read topup %s: %v", id, err)
	}
	return r
}

// pendingTopup membuat top-up Rp10.000 lewat repository untuk wallet user baru.
func pendingTopup(t *testing.T, pool *pgxpool.Pool) domain.Topup {
	t.Helper()
	w := walletWithBalance(t, pool, "budi@example.com", 0)
	topup, err := postgres.NewTopupRepository(pool).CreateTopup(t.Context(), w.ID, 1_000_000)
	if err != nil {
		t.Fatalf("CreateTopup: %v", err)
	}
	return topup
}

// topupWithStatus membuat top-up pending lalu mengubah statusnya lewat SQL (paid ikut mengisi paid_at).
func topupWithStatus(t *testing.T, pool *pgxpool.Pool, status domain.TopupStatus) domain.Topup {
	t.Helper()
	topup := pendingTopup(t, pool)
	exec(t, pool, `
		UPDATE topups SET status = $2, paid_at = CASE WHEN $2 = 'paid' THEN now() END
		WHERE id = $1`, topup.ID, string(status))
	return topup
}
