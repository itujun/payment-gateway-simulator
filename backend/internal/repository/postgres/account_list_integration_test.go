//go:build integration

package postgres_test

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

// accountFixture berisi akun dari ketiga role, dengan created_at yang diatur supaya urutannya pasti.
type accountFixture struct {
	budi, toko, admin  uuid.UUID
	twins              []uuid.UUID // tiga akun dengan created_at kembar, terurut id menurun
	underscore, letter uuid.UUID   // budi_1 dan budix1: hanya beda _ dan x
	percent            uuid.UUID   // email yang memuat %
	backslash          uuid.UUID   // email yang memuat \, karakter escape LIKE
}

// all adalah urutan lengkap yang diharapkan: created_at lalu id, menurun.
func (f accountFixture) all() []uuid.UUID {
	return slices.Concat([]uuid.UUID{f.budi, f.toko, f.admin}, f.twins, []uuid.UUID{f.underscore, f.letter, f.percent, f.backslash})
}

func newAccountFixture(t *testing.T, pool *pgxpool.Pool) accountFixture {
	t.Helper()
	repo := postgres.NewUserRepository(pool)
	at := func(id uuid.UUID, createdAt time.Time) uuid.UUID {
		exec(t, pool, "UPDATE users SET created_at = $2 WHERE id = $1", id, createdAt)
		return id
	}
	user := func(email string, createdAt time.Time) uuid.UUID {
		return at(createUser(t, pool, email).ID, createdAt)
	}

	var f accountFixture
	f.budi = user("budi@example.com", listBase)
	exec(t, pool, "UPDATE wallets SET balance = 1500.50 WHERE user_id = $1", f.budi)

	toko, _, err := repo.CreateUserWithMerchant(t.Context(), "toko@example.com", "hash", newMerchant("toko"))
	if err != nil {
		t.Fatalf("CreateUserWithMerchant: %v", err)
	}
	f.toko = at(toko.ID, listBase.Add(-time.Minute))
	// Akun nonaktif tetap tampil: admin perlu melihatnya untuk mengaktifkan lagi (T2.17c).
	exec(t, pool, "UPDATE merchants SET balance = 250000.00 WHERE user_id = $1", f.toko)
	exec(t, pool, "UPDATE users SET is_active = false WHERE id = $1", f.toko)

	admin, err := repo.CreateAdmin(t.Context(), "admin@paywaysim.id", "hash")
	if err != nil {
		t.Fatalf("CreateAdmin: %v", err)
	}
	f.admin = at(admin.ID, listBase.Add(-2*time.Minute))

	for _, email := range []string{"kembar1@example.com", "kembar2@example.com", "kembar3@example.com"} {
		f.twins = append(f.twins, user(email, listBase.Add(-3*time.Minute)))
	}
	slices.SortFunc(f.twins, func(a, b uuid.UUID) int { return -uuidCompare(a, b) })

	f.underscore = user("budi_1@example.com", listBase.Add(-time.Hour))
	f.letter = user("budix1@example.com", listBase.Add(-time.Hour-time.Minute))
	f.percent = user("diskon%50@example.com", listBase.Add(-time.Hour-2*time.Minute))
	// Register lewat API menolak \ tanpa tanda kutip, tetapi kolom email tidak: q tetap harus
	// mencarinya apa adanya, karena \ adalah karakter escape LIKE.
	f.backslash = user(`garis\miring@example.com`, listBase.Add(-time.Hour-3*time.Minute))
	return f
}

func TestListAccounts(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewUserRepository(pool)
	f := newAccountFixture(t, pool)

	all, err := repo.ListAccounts(t.Context(), domain.AccountFilter{Page: domain.PageFilter{Limit: 100}})
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	if got := accountIDs(all); !slices.Equal(got, f.all()) {
		t.Fatalf("order = %v, want %v (created_at, then id, descending)", got, f.all())
	}

	budi, toko, admin := all[0], all[1], all[2]
	if budi.Email != "budi@example.com" || budi.Role != domain.RoleUser || !budi.IsActive || !budi.CreatedAt.Equal(listBase) ||
		budi.Wallet == nil || budi.Wallet.Balance != 150050 || budi.Merchant != nil {
		t.Errorf("budi = %+v (wallet %+v), want an active user with a Rp1.500,50 wallet and no merchant", budi, budi.Wallet)
	}
	if toko.Role != domain.RoleMerchant || toko.IsActive || toko.Wallet != nil || toko.Merchant == nil ||
		toko.Merchant.BusinessName != "TokoKopi" || toko.Merchant.Balance != 25000000 {
		t.Errorf("toko = %+v (merchant %+v), want an inactive merchant TokoKopi with Rp250.000 and no wallet", toko, toko.Merchant)
	}
	if admin.Role != domain.RoleAdmin || admin.Wallet != nil || admin.Merchant != nil {
		t.Errorf("admin = %+v, want an admin without wallet and merchant", admin)
	}
	assertUTC(t, budi.CreatedAt, budi.UpdatedAt)

	// Halaman berukuran 2 memotong kelompok akun kembar di tengah, tanpa baris terlewat atau ganda.
	var paged []uuid.UUID
	var cursor *domain.Cursor
	for page := 0; page < 10; page++ {
		rows, err := repo.ListAccounts(t.Context(), domain.AccountFilter{Page: domain.PageFilter{Limit: 2, Cursor: cursor}})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		paged = append(paged, accountIDs(rows)...)
		if len(rows) < 2 {
			break
		}
		last := rows[len(rows)-1]
		cursor = &domain.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	if !slices.Equal(paged, f.all()) {
		t.Errorf("paged = %v, want %v", paged, f.all())
	}
}

func TestListAccounts_Filters(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewUserRepository(pool)
	f := newAccountFixture(t, pool)
	role := func(r domain.Role) *domain.Role { return &r }

	tests := []struct {
		name   string
		filter domain.AccountFilter
		want   []uuid.UUID
	}{
		{"role user", domain.AccountFilter{Role: role(domain.RoleUser)},
			slices.Concat([]uuid.UUID{f.budi}, f.twins, []uuid.UUID{f.underscore, f.letter, f.percent, f.backslash})},
		{"role merchant", domain.AccountFilter{Role: role(domain.RoleMerchant)}, []uuid.UUID{f.toko}},
		{"role admin", domain.AccountFilter{Role: role(domain.RoleAdmin)}, []uuid.UUID{f.admin}},
		{"part of the email", domain.AccountFilter{EmailContains: "budi"}, []uuid.UUID{f.budi, f.underscore, f.letter}},
		{"domain part", domain.AccountFilter{EmailContains: "@paywaysim"}, []uuid.UUID{f.admin}},
		// _ dan % dari admin dicari apa adanya, bukan sebagai wildcard LIKE.
		{"underscore is literal", domain.AccountFilter{EmailContains: "budi_1"}, []uuid.UUID{f.underscore}},
		{"lone underscore", domain.AccountFilter{EmailContains: "_"}, []uuid.UUID{f.underscore}},
		{"percent is literal", domain.AccountFilter{EmailContains: "%"}, []uuid.UUID{f.percent}},
		{"backslash is literal", domain.AccountFilter{EmailContains: `\`}, []uuid.UUID{f.backslash}},
		{"role and email together", domain.AccountFilter{Role: role(domain.RoleMerchant), EmailContains: "budi"}, nil},
		{"no match", domain.AccountFilter{EmailContains: "tidak-ada"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.filter.Page = domain.PageFilter{Limit: 100}
			rows, err := repo.ListAccounts(t.Context(), tt.filter)
			if err != nil {
				t.Fatalf("ListAccounts: %v", err)
			}
			if got := accountIDs(rows); !slices.Equal(got, tt.want) {
				t.Errorf("accounts = %v, want %v", got, tt.want)
			}
		})
	}
}

// Limit 0 di SQL berarti "tanpa baris" dan tidak menghasilkan error, jadi bug pemanggil akan terlihat
// seperti daftar kosong. Repository menolaknya.
func TestListAccounts_InvalidLimit(t *testing.T) {
	repo := postgres.NewUserRepository(testdb.New(t))

	for _, limit := range []int{0, -1} {
		if _, err := repo.ListAccounts(t.Context(), domain.AccountFilter{Page: domain.PageFilter{Limit: limit}}); err == nil {
			t.Errorf("limit %d: err = nil, want an error", limit)
		}
	}
}

func TestListAccounts_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewUserRepository(pool)
	pool.Close()

	if _, err := repo.ListAccounts(t.Context(), domain.AccountFilter{Page: domain.PageFilter{Limit: 1}}); err == nil {
		t.Error("err = nil, want a database error")
	}
}

func accountIDs(rows []domain.Account) []uuid.UUID {
	var out []uuid.UUID
	for _, a := range rows {
		out = append(out, a.ID)
	}
	return out
}
