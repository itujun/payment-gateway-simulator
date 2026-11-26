package wallet

import (
	"encoding/base64"
	"errors"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// historyRows membuat n baris ledger dengan waktu menurun satu menit per baris, seperti urutan repository.
func historyRows(n int) []domain.Transaction {
	start := time.Date(2026, 11, 26, 3, 0, 0, 123456000, time.UTC)
	rows := make([]domain.Transaction, n)
	for i := range rows {
		rows[i] = domain.Transaction{
			ID:        uuid.New(),
			Type:      domain.TransactionTopupSimulated,
			Amount:    1_000_000,
			CreatedAt: start.Add(-time.Duration(i) * time.Minute),
		}
	}
	return rows
}

func walletOwner() *domain.Wallet {
	return &domain.Wallet{ID: uuid.New(), UserID: uuid.New()}
}

func TestListTransactions_PassesFilter(t *testing.T) {
	owner := walletOwner()
	repo := &fakeWallets{existing: owner}
	svc := NewService(repo)
	cursor := domain.TransactionCursor{CreatedAt: time.Date(2026, 11, 20, 1, 2, 3, 456789000, time.UTC), ID: uuid.New()}

	_, err := svc.ListTransactions(t.Context(), ListTransactionsInput{
		UserID: owner.UserID,
		Types:  []string{"transfer_in", "transfer_out"},
		From:   "2026-11-01T00:00:00+07:00",
		To:     "2026-12-01T00:00:00+07:00",
		Limit:  "5",
		Cursor: encodeCursor(cursor),
	})
	if err != nil {
		t.Fatalf("ListTransactions: %v", err)
	}
	if repo.listFilter == nil {
		t.Fatal("repository was not called")
	}
	got := *repo.listFilter
	if repo.listWalletID != owner.ID {
		t.Errorf("wallet ID = %s, want the caller's wallet %s", repo.listWalletID, owner.ID)
	}
	if want := []domain.TransactionType{domain.TransactionTransferIn, domain.TransactionTransferOut}; !slices.Equal(got.Types, want) {
		t.Errorf("types = %v, want %v", got.Types, want)
	}
	// 1 November 00:00 WIB = 31 Oktober 17:00 UTC: momen yang sama, apa pun zona tulisannya.
	if wantFrom := time.Date(2026, 10, 31, 17, 0, 0, 0, time.UTC); got.From == nil || !got.From.Equal(wantFrom) {
		t.Errorf("from = %v, want %v", got.From, wantFrom)
	}
	if wantTo := time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC); got.To == nil || !got.To.Equal(wantTo) {
		t.Errorf("to = %v, want %v", got.To, wantTo)
	}
	// Satu baris lebih dari permintaan client, untuk tahu ada halaman berikutnya.
	if got.Limit != 6 {
		t.Errorf("limit = %d, want 6 (5 + 1)", got.Limit)
	}
	if got.Cursor == nil || !got.Cursor.CreatedAt.Equal(cursor.CreatedAt) || got.Cursor.ID != cursor.ID {
		t.Errorf("cursor = %+v, want %+v", got.Cursor, cursor)
	}
}

func TestListTransactions_Defaults(t *testing.T) {
	owner := walletOwner()
	repo := &fakeWallets{existing: owner}

	page, err := NewService(repo).ListTransactions(t.Context(), ListTransactionsInput{UserID: owner.UserID})
	if err != nil {
		t.Fatalf("ListTransactions: %v", err)
	}
	got := *repo.listFilter
	if got.Types != nil || got.From != nil || got.To != nil || got.Cursor != nil {
		t.Errorf("filter = %+v, want no type, time, or cursor bounds", got)
	}
	if got.Limit != defaultHistoryLimit+1 {
		t.Errorf("limit = %d, want %d", got.Limit, defaultHistoryLimit+1)
	}
	if len(page.Transactions) != 0 || page.NextCursor != "" {
		t.Errorf("page = %+v, want empty last page", page)
	}
}

func TestListTransactions_Pages(t *testing.T) {
	tests := []struct {
		name      string
		rows      int // jumlah baris yang dikembalikan repository (maksimal limit + 1)
		wantRows  int
		wantNext  bool
		nextIndex int // baris yang menjadi cursor halaman berikutnya
	}{
		{name: "more rows than the page", rows: 4, wantRows: 3, wantNext: true, nextIndex: 2},
		{name: "exactly one page", rows: 3, wantRows: 3},
		{name: "partial page", rows: 1, wantRows: 1},
		{name: "no rows", rows: 0, wantRows: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			owner := walletOwner()
			rows := historyRows(tt.rows)
			repo := &fakeWallets{existing: owner, listResult: rows}

			page, err := NewService(repo).ListTransactions(t.Context(), ListTransactionsInput{UserID: owner.UserID, Limit: "3"})
			if err != nil {
				t.Fatalf("ListTransactions: %v", err)
			}
			if len(page.Transactions) != tt.wantRows {
				t.Errorf("got %d rows, want %d", len(page.Transactions), tt.wantRows)
			}
			if !tt.wantNext {
				if page.NextCursor != "" {
					t.Errorf("next cursor = %q, want empty (last page)", page.NextCursor)
				}
				return
			}
			next, err := decodeCursor(page.NextCursor)
			if err != nil {
				t.Fatalf("decode next cursor %q: %v", page.NextCursor, err)
			}
			last := rows[tt.nextIndex]
			if !next.CreatedAt.Equal(last.CreatedAt) || next.ID != last.ID {
				t.Errorf("next cursor = %+v, want position of the last returned row %+v", next, last)
			}
		})
	}
}

// Filter yang tidak sah ditolak sebelum database disentuh, bahkan sebelum wallet dicari.
func TestListTransactions_RejectsBeforeRepository(t *testing.T) {
	b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	tests := []struct {
		name    string
		in      ListTransactionsInput
		wantErr error
	}{
		{name: "unknown type", in: ListTransactionsInput{Types: []string{"transfer"}}, wantErr: domain.ErrInvalidTransactionType},
		{name: "type in wrong case", in: ListTransactionsInput{Types: []string{"TOPUP"}}, wantErr: domain.ErrInvalidTransactionType},
		{name: "one bad type among good ones", in: ListTransactionsInput{Types: []string{"topup", "x"}}, wantErr: domain.ErrInvalidTransactionType},
		{name: "date without time", in: ListTransactionsInput{From: "2026-11-01"}, wantErr: domain.ErrInvalidTimeRange},
		{name: "time without zone", in: ListTransactionsInput{To: "2026-11-01T00:00:00"}, wantErr: domain.ErrInvalidTimeRange},
		{name: "from equals to", in: ListTransactionsInput{From: "2026-11-01T00:00:00Z", To: "2026-11-01T07:00:00+07:00"}, wantErr: domain.ErrInvalidTimeRange},
		{name: "from after to", in: ListTransactionsInput{From: "2026-12-01T00:00:00Z", To: "2026-11-01T00:00:00Z"}, wantErr: domain.ErrInvalidTimeRange},
		{name: "limit zero", in: ListTransactionsInput{Limit: "0"}, wantErr: domain.ErrInvalidPageLimit},
		{name: "limit above max", in: ListTransactionsInput{Limit: "101"}, wantErr: domain.ErrInvalidPageLimit},
		{name: "negative limit", in: ListTransactionsInput{Limit: "-1"}, wantErr: domain.ErrInvalidPageLimit},
		{name: "fractional limit", in: ListTransactionsInput{Limit: "20.5"}, wantErr: domain.ErrInvalidPageLimit},
		{name: "limit not a number", in: ListTransactionsInput{Limit: "all"}, wantErr: domain.ErrInvalidPageLimit},
		{name: "cursor not base64", in: ListTransactionsInput{Cursor: "!!!"}, wantErr: domain.ErrInvalidCursor},
		{name: "cursor without separator", in: ListTransactionsInput{Cursor: b64("2026-11-01T00:00:00Z")}, wantErr: domain.ErrInvalidCursor},
		{name: "cursor with bad time", in: ListTransactionsInput{Cursor: b64("kemarin_" + uuid.NewString())}, wantErr: domain.ErrInvalidCursor},
		{name: "cursor with bad id", in: ListTransactionsInput{Cursor: b64("2026-11-01T00:00:00Z_abc")}, wantErr: domain.ErrInvalidCursor},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			owner := walletOwner()
			repo := &fakeWallets{existing: owner}
			tt.in.UserID = owner.UserID

			page, err := NewService(repo).ListTransactions(t.Context(), tt.in)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if page.Transactions != nil || page.NextCursor != "" {
				t.Errorf("page = %+v, want zero value", page)
			}
			if repo.requested != uuid.Nil || repo.listFilter != nil {
				t.Error("repository was called for an invalid filter")
			}
		})
	}
}

func TestListTransactions_RepositoryErrors(t *testing.T) {
	errDB := errors.New("connection refused")
	tests := []struct {
		name       string
		walletErr  error
		listErr    error
		wantErr    error
		wantListed bool
	}{
		// Riwayat tidak boleh dibaca sebelum wallet dan status akun dipastikan.
		{name: "no wallet", walletErr: domain.ErrWalletNotFound, wantErr: domain.ErrWalletNotFound},
		{name: "disabled account", walletErr: domain.ErrUserInactive, wantErr: domain.ErrUserInactive},
		{name: "database error on wallet", walletErr: errDB, wantErr: errDB},
		{name: "database error on history", listErr: errDB, wantErr: errDB, wantListed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			owner := walletOwner()
			repo := &fakeWallets{existing: owner, err: tt.walletErr, listErr: tt.listErr}

			_, err := NewService(repo).ListTransactions(t.Context(), ListTransactionsInput{UserID: owner.UserID})
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if listed := repo.listFilter != nil; listed != tt.wantListed {
				t.Errorf("history listed = %v, want %v", listed, tt.wantListed)
			}
		})
	}
}

// Cursor harus mengembalikan posisi yang sama persis, termasuk mikrodetik dari PostgreSQL.
// Satu mikrodetik hilang berarti baris bisa terlewat atau muncul dua kali.
func TestCursor_RoundTrip(t *testing.T) {
	wib := time.FixedZone("WIB", 7*60*60)
	want := domain.TransactionCursor{CreatedAt: time.Date(2026, 11, 26, 10, 0, 0, 123456000, wib), ID: uuid.New()}

	encoded := encodeCursor(want)
	got, err := decodeCursor(encoded)
	if err != nil {
		t.Fatalf("decodeCursor(%q): %v", encoded, err)
	}
	if !got.CreatedAt.Equal(want.CreatedAt) || got.ID != want.ID {
		t.Errorf("round trip = %+v, want %+v", got, want)
	}
	// Aman ditaruh di query string tanpa escape.
	if escaped := url.QueryEscape(encoded); escaped != encoded {
		t.Errorf("cursor %q needs URL escaping (%q)", encoded, escaped)
	}
}
