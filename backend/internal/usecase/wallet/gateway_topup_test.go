package wallet

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// fakeTopups mencatat panggilan ke tabel topups. created dikembalikan CreateTopup.
type fakeTopups struct {
	created   domain.Topup
	createErr error
	attachErr error
	markErr   error

	// createCalls dan argumennya; nol berarti CreateTopup tidak dipanggil.
	createCalls    int
	createdFor     uuid.UUID
	createdAmount  domain.Money
	attached       *domain.PaymentSession
	attachedID     uuid.UUID
	markedID       uuid.UUID
	markCalls      int
	markCtxErr     error // ctx.Err() saat MarkTopupFailed dipanggil
	markHasTimeout bool

	// Untuk notifikasi: byOrder dikembalikan GetTopupByOrderID (nil = ErrTopupNotFound).
	byOrder     *domain.Topup
	getErr      error
	expireErr   error
	gotOrderID  string
	expiredID   uuid.UUID
	expireCalls int
	creditErr   error
	creditedID  uuid.UUID
	creditCalls int

	// Untuk GetTopup: owned dikembalikan GetUserTopup (nil = ErrTopupNotFound).
	owned         *domain.Topup
	ownedErr      error
	gotOwnerUser  uuid.UUID
	gotOwnerTopup uuid.UUID
}

func (f *fakeTopups) GetUserTopup(_ context.Context, userID, id uuid.UUID) (domain.Topup, error) {
	f.gotOwnerUser, f.gotOwnerTopup = userID, id
	if f.ownedErr != nil {
		return domain.Topup{}, f.ownedErr
	}
	if f.owned == nil {
		return domain.Topup{}, domain.ErrTopupNotFound
	}
	return *f.owned, nil
}

func (f *fakeTopups) CreateTopup(_ context.Context, walletID uuid.UUID, amount domain.Money) (domain.Topup, error) {
	f.createCalls++
	f.createdFor, f.createdAmount = walletID, amount
	if f.createErr != nil {
		return domain.Topup{}, f.createErr
	}
	return f.created, nil
}

func (f *fakeTopups) AttachPaymentSession(_ context.Context, id uuid.UUID, session domain.PaymentSession) error {
	f.attachedID, f.attached = id, &session
	return f.attachErr
}

func (f *fakeTopups) MarkTopupFailed(ctx context.Context, id uuid.UUID) error {
	f.markCalls++
	f.markedID = id
	f.markCtxErr = ctx.Err()
	_, f.markHasTimeout = ctx.Deadline()
	return f.markErr
}

func (f *fakeTopups) MarkTopupExpired(_ context.Context, id uuid.UUID) error {
	f.expireCalls++
	f.expiredID = id
	return f.expireErr
}

func (f *fakeTopups) CreditTopup(_ context.Context, id uuid.UUID) error {
	f.creditCalls++
	f.creditedID = id
	return f.creditErr
}

func (f *fakeTopups) GetTopupByOrderID(_ context.Context, orderID string) (domain.Topup, error) {
	f.gotOrderID = orderID
	if f.getErr != nil {
		return domain.Topup{}, f.getErr
	}
	if f.byOrder == nil {
		return domain.Topup{}, domain.ErrTopupNotFound
	}
	return *f.byOrder, nil
}

// fakeGateway mengembalikan session atau err, dan mencatat permintaan. cancel, bila diisi,
// dipanggil sebelum menjawab: meniru client yang menutup tab saat Midtrans sedang dipanggil.
type fakeGateway struct {
	session domain.PaymentSession
	err     error
	cancel  context.CancelFunc

	req   *domain.PaymentSessionRequest
	calls int

	// Untuk notifikasi: notification/verifyErr dari VerifyNotification, status/statusErr dari
	// GetPaymentStatus.
	notification  domain.PaymentNotification
	verifyErr     error
	verifiedBody  string
	status        domain.PaymentStatus
	statusErr     error
	statusOrderID string
	statusCalls   int
}

func (f *fakeGateway) CreatePaymentSession(_ context.Context, req domain.PaymentSessionRequest) (domain.PaymentSession, error) {
	f.calls++
	f.req = &req
	if f.cancel != nil {
		f.cancel()
	}
	return f.session, f.err
}

func (f *fakeGateway) VerifyNotification(body []byte) (domain.PaymentNotification, error) {
	f.verifiedBody = string(body)
	return f.notification, f.verifyErr
}

func (f *fakeGateway) GetPaymentStatus(_ context.Context, orderID string) (domain.PaymentStatus, error) {
	f.statusCalls++
	f.statusOrderID = orderID
	return f.status, f.statusErr
}

// topupFixture adalah satu user dengan wallet, top-up pending yang akan dibuat repository,
// dan sesi Snap yang akan diberikan gateway.
type topupFixture struct {
	wallets *fakeWallets
	topups  *fakeTopups
	gateway *fakeGateway
	userID  uuid.UUID
	topup   domain.Topup
}

func newTopupFixture() topupFixture {
	w := &domain.Wallet{ID: uuid.New(), UserID: uuid.New()}
	id := uuid.MustParse("0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f")
	topup := domain.Topup{
		ID:       id,
		WalletID: w.ID,
		OrderID:  id.String(),
		Amount:   5_000_000,
		Status:   domain.TopupPending,
		// Pecahan detik seperti created_at asli dari PostgreSQL.
		CreatedAt: time.Date(2026, 11, 28, 10, 15, 30, 482_913_000, time.UTC),
	}
	topup.UpdatedAt = topup.CreatedAt
	return topupFixture{
		wallets: &fakeWallets{existing: w},
		topups:  &fakeTopups{created: topup},
		gateway: &fakeGateway{session: domain.PaymentSession{Token: "snap-token", RedirectURL: "https://app.sandbox.midtrans.com/snap/v4/redirection/snap-token"}},
		userID:  w.UserID,
		topup:   topup,
	}
}

func (f topupFixture) service() *TopupService {
	return NewTopupService(f.wallets, f.topups, f.gateway)
}

func TestCreateTopup(t *testing.T) {
	f := newTopupFixture()

	got, err := f.service().CreateTopup(t.Context(), TopupInput{UserID: f.userID, Amount: "50000"})
	if err != nil {
		t.Fatalf("CreateTopup: %v", err)
	}

	if f.wallets.requested != f.userID {
		t.Errorf("wallet requested for %s, want %s", f.wallets.requested, f.userID)
	}
	if f.topups.createdFor != f.topup.WalletID || f.topups.createdAmount != 5_000_000 {
		t.Errorf("CreateTopup(%s, %d), want (%s, 5000000)", f.topups.createdFor, f.topups.createdAmount, f.topup.WalletID)
	}

	// Awal masa berlaku dipotong ke detik, sama dengan yang dibaca Midtrans.
	start := time.Date(2026, 11, 28, 10, 15, 30, 0, time.UTC)
	wantReq := domain.PaymentSessionRequest{OrderID: f.topup.OrderID, Amount: 5_000_000, StartTime: start, Expiry: 60 * time.Minute}
	if f.gateway.req == nil || *f.gateway.req != wantReq {
		t.Errorf("gateway request = %+v, want %+v", f.gateway.req, wantReq)
	}

	if f.topups.attached == nil || *f.topups.attached != f.gateway.session || f.topups.attachedID != f.topup.ID {
		t.Errorf("attached %+v to %s, want the Snap session on %s", f.topups.attached, f.topups.attachedID, f.topup.ID)
	}
	if f.topups.markCalls != 0 {
		t.Errorf("MarkTopupFailed called %d times, want 0", f.topups.markCalls)
	}

	if got.Session != f.gateway.session {
		t.Errorf("Session = %+v, want %+v", got.Session, f.gateway.session)
	}
	if got.Topup.ID != f.topup.ID || got.Topup.Status != domain.TopupPending ||
		got.Topup.SnapToken == nil || *got.Topup.SnapToken != "snap-token" ||
		got.Topup.RedirectURL == nil || *got.Topup.RedirectURL != f.gateway.session.RedirectURL {
		t.Errorf("Topup = %+v, want the pending topup with its Snap session", got.Topup)
	}
	if want := start.Add(60 * time.Minute); !got.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %v, want %v", got.ExpiresAt, want)
	}
}

// Nominal dan akun ditolak sebelum baris top-up dibuat dan sebelum Midtrans dipanggil.
func TestCreateTopup_RejectsBeforeTopup(t *testing.T) {
	tests := []struct {
		name    string
		amount  string
		prepare func(*topupFixture)
		wantErr error
	}{
		{name: "bad format", amount: "50.000", wantErr: domain.ErrInvalidMoney},
		{name: "cents", amount: "50000.50", wantErr: domain.ErrInvalidTopupAmount},
		{name: "below minimum", amount: "9999", wantErr: domain.ErrInvalidTopupAmount},
		{name: "above maximum", amount: "10000001", wantErr: domain.ErrInvalidTopupAmount},
		{
			name: "no wallet", amount: "50000",
			prepare: func(f *topupFixture) { f.wallets.existing = nil },
			wantErr: domain.ErrWalletNotFound,
		},
		{
			name: "inactive account", amount: "50000",
			prepare: func(f *topupFixture) { f.wallets.err = domain.ErrUserInactive },
			wantErr: domain.ErrUserInactive,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTopupFixture()
			if tt.prepare != nil {
				tt.prepare(&f)
			}

			got, err := f.service().CreateTopup(t.Context(), TopupInput{UserID: f.userID, Amount: tt.amount})
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if got != (TopupResult{}) {
				t.Errorf("result = %+v, want zero value", got)
			}
			if f.topups.createCalls != 0 || f.gateway.calls != 0 {
				t.Errorf("CreateTopup called %d times, gateway %d times; want 0", f.topups.createCalls, f.gateway.calls)
			}
		})
	}
}

// Baris top-up yang gagal disimpan berarti Midtrans tidak boleh dipanggil: tanpa baris,
// notifikasi untuk order itu tidak akan menemukan apa-apa.
func TestCreateTopup_CreateFails(t *testing.T) {
	f := newTopupFixture()
	errDB := errors.New("connection refused")
	f.topups.createErr = errDB

	if _, err := f.service().CreateTopup(t.Context(), TopupInput{UserID: f.userID, Amount: "50000"}); !errors.Is(err, errDB) {
		t.Errorf("err = %v, want %v", err, errDB)
	}
	if f.gateway.calls != 0 {
		t.Errorf("gateway called %d times, want 0", f.gateway.calls)
	}
}

// Gateway gagal → top-up ditandai failed (client tidak menerima link), dan error gateway
// diteruskan supaya handler menjawab 502.
func TestCreateTopup_GatewayFails(t *testing.T) {
	f := newTopupFixture()
	f.gateway.err = errors.Join(domain.ErrPaymentGatewayUnavailable, errors.New("HTTP 401: Unauthorized"))

	got, err := f.service().CreateTopup(t.Context(), TopupInput{UserID: f.userID, Amount: "50000"})
	if !errors.Is(err, domain.ErrPaymentGatewayUnavailable) {
		t.Errorf("err = %v, want %v", err, domain.ErrPaymentGatewayUnavailable)
	}
	if got != (TopupResult{}) {
		t.Errorf("result = %+v, want zero value", got)
	}
	if f.topups.markCalls != 1 || f.topups.markedID != f.topup.ID {
		t.Errorf("MarkTopupFailed called %d times on %s, want once on %s", f.topups.markCalls, f.topups.markedID, f.topup.ID)
	}
	if !f.topups.markHasTimeout {
		t.Error("MarkTopupFailed ctx has no deadline, want markFailedTimeout")
	}
	if f.topups.attached != nil {
		t.Errorf("AttachPaymentSession called with %+v, want no call", f.topups.attached)
	}
}

// Client menutup tab saat Midtrans dipanggil: ctx request batal, tapi top-up tetap harus
// ditandai failed lewat ctx yang tidak ikut batal.
func TestCreateTopup_ClientGone(t *testing.T) {
	f := newTopupFixture()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.gateway.cancel = cancel
	f.gateway.err = context.Canceled

	_, err := f.service().CreateTopup(ctx, TopupInput{UserID: f.userID, Amount: "50000"})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want %v", err, context.Canceled)
	}
	if f.topups.markCalls != 1 {
		t.Fatalf("MarkTopupFailed called %d times, want 1", f.topups.markCalls)
	}
	if f.topups.markCtxErr != nil {
		t.Errorf("MarkTopupFailed ctx already done (%v); the write must survive the canceled request", f.topups.markCtxErr)
	}
}

// Penandaan failed yang juga gagal tidak boleh menyembunyikan error gateway: keduanya terlihat.
func TestCreateTopup_MarkFailedFails(t *testing.T) {
	f := newTopupFixture()
	f.gateway.err = domain.ErrPaymentGatewayUnavailable
	errDB := errors.New("connection refused")
	f.topups.markErr = errDB

	_, err := f.service().CreateTopup(t.Context(), TopupInput{UserID: f.userID, Amount: "50000"})
	if !errors.Is(err, domain.ErrPaymentGatewayUnavailable) || !errors.Is(err, errDB) {
		t.Errorf("err = %v, want both %v and %v", err, domain.ErrPaymentGatewayUnavailable, errDB)
	}
}

// Sesi yang gagal disimpan: client tidak menerima link, jadi tidak ada sesi yang dikembalikan.
func TestCreateTopup_AttachFails(t *testing.T) {
	f := newTopupFixture()
	errDB := errors.New("connection refused")
	f.topups.attachErr = errDB

	got, err := f.service().CreateTopup(t.Context(), TopupInput{UserID: f.userID, Amount: "50000"})
	if !errors.Is(err, errDB) {
		t.Errorf("err = %v, want %v", err, errDB)
	}
	if got != (TopupResult{}) {
		t.Errorf("result = %+v, want zero value", got)
	}
}

func TestGetTopup(t *testing.T) {
	f := newTopupFixture()
	paidAt := f.topup.CreatedAt.Add(90 * time.Second)
	owned := f.topup
	owned.Status, owned.PaidAt = domain.TopupPaid, &paidAt
	f.topups.owned = &owned

	got, err := f.service().GetTopup(t.Context(), f.userID, f.topup.ID)
	if err != nil {
		t.Fatalf("GetTopup: %v", err)
	}

	if f.topups.gotOwnerUser != f.userID || f.topups.gotOwnerTopup != f.topup.ID {
		t.Errorf("repository asked for user %s topup %s, want %s %s",
			f.topups.gotOwnerUser, f.topups.gotOwnerTopup, f.userID, f.topup.ID)
	}
	if got.Topup.Status != domain.TopupPaid || got.Topup.PaidAt == nil || !got.Topup.PaidAt.Equal(paidAt) {
		t.Errorf("topup = %+v, want the repository row unchanged", got.Topup)
	}
	// Sama dengan batas bayar saat top-up dibuat: created_at dipotong ke detik + 60 menit.
	if want := time.Date(2026, 11, 28, 11, 15, 30, 0, time.UTC); !got.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %s, want %s", got.ExpiresAt, want)
	}
	// Link pembayaran tidak diulang di sini.
	if got.Session != (domain.PaymentSession{}) {
		t.Errorf("Session = %+v, want empty", got.Session)
	}
}

func TestGetTopup_Errors(t *testing.T) {
	dbErr := errors.New("connection refused")
	tests := []struct {
		name    string
		repoErr error
		want    error
	}{
		{name: "not found or not owned", want: domain.ErrTopupNotFound},
		{name: "repository fails", repoErr: dbErr, want: dbErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTopupFixture()
			f.topups.ownedErr = tt.repoErr

			_, err := f.service().GetTopup(t.Context(), f.userID, f.topup.ID)
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}
