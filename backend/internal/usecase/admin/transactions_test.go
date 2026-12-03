package admin

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/keyset"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/ledgerfilter"
)

// fakeTransactions mencatat filter yang diterima dan mengembalikan hasil yang diatur.
type fakeTransactions struct {
	filter *domain.AdminTransactionFilter
	rows   []domain.AdminTransaction
	err    error
}

func (f *fakeTransactions) ListAdminTransactions(_ context.Context, filter domain.AdminTransactionFilter) ([]domain.AdminTransaction, error) {
	f.filter = &filter
	return f.rows, f.err
}

// transactionsAt membuat n baris ledger dengan created_at menurun, seperti urutan dari repository.
func transactionsAt(n int) []domain.AdminTransaction {
	base := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	rows := make([]domain.AdminTransaction, n)
	for i := range rows {
		rows[i] = domain.AdminTransaction{
			Transaction: domain.Transaction{ID: uuid.New(), Type: domain.TransactionTopupSimulated, CreatedAt: base.Add(-time.Duration(i) * time.Minute)},
			OwnerEmail:  "budi@example.com",
		}
	}
	return rows
}

func TestListTransactions(t *testing.T) {
	rows := transactionsAt(3)
	transactions := &fakeTransactions{rows: rows}
	walletID := uuid.MustParse("019a0000-0000-7000-8000-0000000000a1")
	cursor := keyset.Encode(domain.Cursor{CreatedAt: time.Date(2026, 12, 3, 11, 0, 0, 0, time.UTC), ID: uuid.New()})

	page, err := NewService(activeAdmin(), nil, transactions, nil, nil).ListTransactions(context.Background(), ListTransactionsInput{
		AdminUserID: testAdminID,
		WalletID:    walletID.String(),
		Input: ledgerfilter.Input{
			Types: []string{"transfer_in", "transfer_out"},
			From:  "2026-12-01T00:00:00+07:00", To: "2026-12-04T00:00:00+07:00",
			Limit: "2", Cursor: cursor,
		},
	})
	if err != nil {
		t.Fatalf("ListTransactions: %v", err)
	}
	f := transactions.filter
	if f == nil {
		t.Fatal("repository was not called")
	}
	if f.WalletID == nil || *f.WalletID != walletID || f.MerchantID != nil {
		t.Errorf("owner = wallet %v, merchant %v, want only wallet %s", f.WalletID, f.MerchantID, walletID)
	}
	wantTypes := []domain.TransactionType{domain.TransactionTransferIn, domain.TransactionTransferOut}
	if len(f.Types) != 2 || f.Types[0] != wantTypes[0] || f.Types[1] != wantTypes[1] {
		t.Errorf("types = %v, want %v", f.Types, wantTypes)
	}
	wantFrom := time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC)
	if f.From == nil || !f.From.Equal(wantFrom) || f.To == nil || !f.To.Equal(wantFrom.Add(72*time.Hour)) {
		t.Errorf("range = [%v, %v), want [%v, +72h)", f.From, f.To, wantFrom)
	}
	wantCursor, _ := keyset.Decode(cursor)
	if f.Limit != 3 || f.Cursor == nil || *f.Cursor != wantCursor {
		t.Errorf("limit = %d, cursor = %v, want 3 (2 + 1) and the decoded cursor", f.Limit, f.Cursor)
	}
	// Baris ketiga hanya penanda halaman berikutnya, tidak ikut dikembalikan.
	if len(page.Transactions) != 2 || page.Transactions[1].ID != rows[1].ID {
		t.Errorf("transactions = %d, want the first 2 rows", len(page.Transactions))
	}
	if want := keyset.Encode(domain.Cursor{CreatedAt: rows[1].CreatedAt, ID: rows[1].ID}); page.NextCursor != want {
		t.Errorf("next cursor = %q, want the position of the last returned row", page.NextCursor)
	}
}

func TestListTransactions_Defaults(t *testing.T) {
	transactions := &fakeTransactions{rows: transactionsAt(2)}
	page, err := NewService(activeAdmin(), nil, transactions, nil, nil).ListTransactions(context.Background(), ListTransactionsInput{AdminUserID: testAdminID})
	if err != nil {
		t.Fatalf("ListTransactions: %v", err)
	}
	f := transactions.filter
	if f.WalletID != nil || f.MerchantID != nil || f.Types != nil || f.From != nil || f.To != nil ||
		f.Cursor != nil || f.Limit != keyset.DefaultLimit+1 {
		t.Errorf("filter = %+v, want every owner and type, no range, first page, default limit + 1", *f)
	}
	if len(page.Transactions) != 2 || page.NextCursor != "" {
		t.Errorf("page = %d rows, cursor %q, want 2 and the last page", len(page.Transactions), page.NextCursor)
	}
}

func TestListTransactions_MerchantOwner(t *testing.T) {
	transactions := &fakeTransactions{}
	merchantID := uuid.MustParse("019a0000-0000-7000-8000-0000000000b1")
	_, err := NewService(activeAdmin(), nil, transactions, nil, nil).ListTransactions(context.Background(), ListTransactionsInput{
		AdminUserID: testAdminID, MerchantID: merchantID.String(),
	})
	if err != nil {
		t.Fatalf("ListTransactions: %v", err)
	}
	if f := transactions.filter; f.MerchantID == nil || *f.MerchantID != merchantID || f.WalletID != nil {
		t.Errorf("owner = wallet %v, merchant %v, want only merchant %s", f.WalletID, f.MerchantID, merchantID)
	}
}

// Query yang tidak sah ditolak sebelum akun admin maupun ledger dibaca. Aturan type, waktu, limit,
// dan cursor milik ledgerfilter (diuji lengkap lewat riwayat wallet); di sini cukup satu per error,
// untuk memastikan semuanya ikut diperiksa.
func TestListTransactions_RejectsBeforeDatabase(t *testing.T) {
	walletID, merchantID := uuid.NewString(), uuid.NewString()
	tests := []struct {
		name    string
		in      ListTransactionsInput
		wantErr error
	}{
		{"unknown type", ListTransactionsInput{Input: ledgerfilter.Input{Types: []string{"transfer"}}}, domain.ErrInvalidTransactionType},
		{"from after to", ListTransactionsInput{Input: ledgerfilter.Input{From: "2026-12-02T00:00:00Z", To: "2026-12-01T00:00:00Z"}}, domain.ErrInvalidTimeRange},
		{"limit too big", ListTransactionsInput{Input: ledgerfilter.Input{Limit: "101"}}, domain.ErrInvalidPageLimit},
		{"broken cursor", ListTransactionsInput{Input: ledgerfilter.Input{Cursor: "bukan-cursor"}}, domain.ErrInvalidCursor},
		{"wallet id not a uuid", ListTransactionsInput{WalletID: "budi"}, ErrInvalidOwnerID},
		{"merchant id not a uuid", ListTransactionsInput{MerchantID: "123"}, ErrInvalidOwnerID},
		{"wallet and merchant together", ListTransactionsInput{WalletID: walletID, MerchantID: merchantID}, ErrConflictingOwnerFilter},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			users, transactions := activeAdmin(), &fakeTransactions{}
			tt.in.AdminUserID = testAdminID
			_, err := NewService(users, nil, transactions, nil, nil).ListTransactions(context.Background(), tt.in)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if users.calls != 0 || transactions.filter != nil {
				t.Errorf("database read (users %d, ledger %v), want none", users.calls, transactions.filter != nil)
			}
		})
	}
}

func TestListTransactions_AdminChecks(t *testing.T) {
	dbErr := errors.New("connection refused")
	tests := []struct {
		name    string
		users   *fakeUsers
		wantErr error
	}{
		{"admin deleted", &fakeUsers{}, domain.ErrUserNotFound},
		{"admin disabled", &fakeUsers{admin: &domain.User{ID: testAdminID, Role: domain.RoleAdmin}}, domain.ErrUserInactive},
		{"database down", &fakeUsers{err: dbErr}, dbErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transactions := &fakeTransactions{rows: transactionsAt(1)}
			_, err := NewService(tt.users, nil, transactions, nil, nil).ListTransactions(context.Background(), ListTransactionsInput{AdminUserID: testAdminID})
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if transactions.filter != nil {
				t.Error("ledger was listed for an admin that failed the check")
			}
		})
	}
}

func TestListTransactions_RepositoryError(t *testing.T) {
	dbErr := errors.New("connection refused")
	_, err := NewService(activeAdmin(), nil, &fakeTransactions{err: dbErr}, nil, nil).ListTransactions(context.Background(), ListTransactionsInput{AdminUserID: testAdminID})
	if !errors.Is(err, dbErr) {
		t.Errorf("err = %v, want %v", err, dbErr)
	}
}
