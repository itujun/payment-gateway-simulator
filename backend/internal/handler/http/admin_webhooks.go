package httphandler

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"github.com/itujun/payment-gateway-simulator/backend/internal/middleware"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/admin"
	"go.uber.org/zap"
)

// adminWebhookResponse adalah satu event webhook di daftar admin: keadaan pengirimannya, tanpa isi
// payload.
type adminWebhookResponse struct {
	ID           uuid.UUID `json:"id" swaggertype:"string" format:"uuid"`
	MerchantID   uuid.UUID `json:"merchant_id" swaggertype:"string" format:"uuid"`
	MerchantName string    `json:"merchant_name" example:"TokoKopi"`
	// PaymentID adalah invoice yang memicu event ini.
	PaymentID uuid.UUID `json:"payment_id" swaggertype:"string" format:"uuid"`
	EventType string    `json:"event_type" example:"payment.succeeded" enums:"payment.succeeded,refund.succeeded,refund.failed"`
	TargetURL string    `json:"target_url" example:"https://toko.example/webhook"`
	Status    string    `json:"status" example:"failed" enums:"pending,retrying,delivered,failed"`
	// AttemptCount adalah jumlah percobaan kirim sejauh ini; 0 berarti belum pernah dicoba.
	AttemptCount int `json:"attempt_count" example:"5"`
	// NextRetryAt adalah jadwal percobaan berikutnya; null setelah delivered atau failed.
	NextRetryAt     *time.Time `json:"next_retry_at" extensions:"x-nullable" format:"date-time"`
	LastAttemptedAt *time.Time `json:"last_attempted_at" extensions:"x-nullable" format:"date-time"`
	// ResponseStatusCode adalah status HTTP dari merchant di percobaan terakhir; null bila belum dicoba
	// atau merchant tidak menjawab (timeout, koneksi ditolak, alamat diblokir).
	ResponseStatusCode *int `json:"response_status_code" extensions:"x-nullable" example:"500"`
	// LastError adalah ringkasan kegagalan terakhir; null bila belum pernah gagal.
	LastError   *string    `json:"last_error" extensions:"x-nullable" example:"merchant answered HTTP 500"`
	DeliveredAt *time.Time `json:"delivered_at" extensions:"x-nullable" format:"date-time"`
	CreatedAt   time.Time  `json:"created_at" format:"date-time"`
} //	@name	AdminWebhook

// adminWebhookPageResponse adalah satu halaman daftar webhook admin, terbaru lebih dulu.
type adminWebhookPageResponse struct {
	// Data selalu array, juga saat kosong, supaya client tidak perlu memeriksa null.
	Data []adminWebhookResponse `json:"data"`
	// NextCursor null berarti halaman terakhir. Selain itu kirim sebagai query cursor untuk halaman berikutnya.
	NextCursor *string `json:"next_cursor" extensions:"x-nullable" example:"MjAyNi0xMi0wM1QwMzowMDowMC41Wl8wMTlhY2IyZC0yZjQ3LTdlODgtOTM4Mi03ZTZmNWE0YjMzYjM"`
} //	@name	AdminWebhookPage

// newAdminWebhookResponse dipakai daftar webhook dan kirim ulang, supaya bentuk event sama.
func newAdminWebhookResponse(w domain.AdminWebhook) adminWebhookResponse {
	return adminWebhookResponse{
		ID:                 w.ID,
		MerchantID:         w.MerchantID,
		MerchantName:       w.MerchantName,
		PaymentID:          w.PaymentRequestID,
		EventType:          string(w.Type),
		TargetURL:          w.TargetURL,
		Status:             string(w.Status),
		AttemptCount:       w.AttemptCount,
		NextRetryAt:        w.NextRetryAt,
		LastAttemptedAt:    w.LastAttemptedAt,
		ResponseStatusCode: w.ResponseStatusCode,
		LastError:          w.LastError,
		DeliveredAt:        w.DeliveredAt,
		CreatedAt:          w.CreatedAt,
	}
}

func newAdminWebhookPageResponse(page admin.WebhookPage) adminWebhookPageResponse {
	data := make([]adminWebhookResponse, len(page.Webhooks))
	for i, w := range page.Webhooks {
		data[i] = newAdminWebhookResponse(w)
	}
	res := adminWebhookPageResponse{Data: data}
	if page.NextCursor != "" {
		res.NextCursor = &page.NextCursor
	}
	return res
}

// listWebhooks menangani GET /api/v1/admin/webhooks: event webhook seluruh merchant, satu halaman per
// request.
//
//	@Summary		List webhook events (admin)
//	@Description	Returns webhook events sent to every merchant, newest first, one page at a time, with their delivery state. The payload is not included.
//	@Description	status=failed lists the events that gave up and can be resent. merchant_id narrows the list to one merchant (ID from GET /admin/users); an unknown ID returns an empty page.
//	@Description	To get the next page, send next_cursor from the previous page as cursor, with the same filters.
//	@Tags			admin
//	@Produce		json
//	@Security		BearerAuth
//	@Param			status		query		string	false	"Only events with this delivery status"	Enums(pending, retrying, delivered, failed)
//	@Param			merchant_id	query		string	false	"Only events sent to this merchant"		format(uuid)
//	@Param			limit		query		integer	false	"Events per page"						minimum(1)	maximum(100)	default(20)
//	@Param			cursor		query		string	false	"next_cursor from the previous page; omit for the first page"
//	@Success		200			{object}	adminWebhookPageResponse
//	@Failure		400			{object}	apierror.Response	"VALIDATION_ERROR"
//	@Failure		401			{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403			{object}	apierror.Response	"FORBIDDEN (not an admin account) or ACCOUNT_DISABLED"
//	@Failure		429			{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429			{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500			{object}	apierror.Response	"INTERNAL_ERROR"
//	@Router			/admin/webhooks [get]
func (h *adminHandler) listWebhooks(c *gin.Context) {
	ctx := c.Request.Context()
	claims, ok := middleware.ClaimsFrom(c)
	if !ok {
		// Bug penyusunan route, bukan kesalahan client: Auth belum dipasang.
		logger.FromContext(ctx).Error("admin webhooks used without Auth")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	page, err := h.admin.ListWebhooks(ctx, admin.ListWebhooksInput{
		AdminUserID: claims.UserID,
		Status:      c.Query("status"),
		MerchantID:  c.Query("merchant_id"),
		Limit:       c.Query("limit"),
		Cursor:      c.Query("cursor"),
	})
	if err != nil {
		writeAdminWebhooksError(c, err)
		return
	}

	// Status pengiriman berubah setiap saat dan target_url milik merchant: jangan disimpan di cache.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, newAdminWebhookPageResponse(page))
}

// writeAdminWebhooksError memetakan error daftar webhook admin. Limit dan cursor memakai pesan yang
// sama dengan daftar lain; sisanya sama dengan route admin lain.
func writeAdminWebhooksError(c *gin.Context, err error) {
	if writePageError(c, err) {
		return
	}
	switch {
	case errors.Is(err, admin.ErrInvalidWebhookStatus):
		writeError(c, http.StatusBadRequest, codeValidationError, "status harus pending, retrying, delivered, atau failed")
	case errors.Is(err, admin.ErrInvalidOwnerID):
		// ErrInvalidOwnerID dipakai bersama daftar transaksi; di sini hanya merchant_id yang bisa salah.
		writeError(c, http.StatusBadRequest, codeValidationError, "merchant_id harus UUID")
	default:
		writeAdminError(c, err, "list admin webhooks failed")
	}
}

// retryWebhook menangani POST /api/v1/admin/webhooks/:id/retry: mengirim ulang event yang sudah
// menyerah (failed).
//
//	@Summary		Resend a failed webhook event (admin)
//	@Description	Schedules a failed event to be sent again now. The delivery worker sends it (signed, with the same event ID), so the response comes before the merchant is contacted: watch the result in GET /admin/webhooks.
//	@Description	This is one extra attempt: attempt_count keeps counting, and if the attempt fails the event goes back to failed. Only failed events can be resent; pending, retrying, and delivered events return WEBHOOK_NOT_RETRYABLE. No request body.
//	@Tags			admin
//	@Produce		json
//	@Security		BearerAuth
//	@Param			id	path		string	true	"Webhook event ID"	format(uuid)
//	@Success		200	{object}	adminWebhookResponse
//	@Failure		400	{object}	apierror.Response	"VALIDATION_ERROR"
//	@Failure		401	{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403	{object}	apierror.Response	"FORBIDDEN (not an admin account) or ACCOUNT_DISABLED"
//	@Failure		404	{object}	apierror.Response	"WEBHOOK_NOT_FOUND"
//	@Failure		409	{object}	apierror.Response	"WEBHOOK_NOT_RETRYABLE"
//	@Failure		429	{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429	{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500	{object}	apierror.Response	"INTERNAL_ERROR"
//	@Router			/admin/webhooks/{id}/retry [post]
func (h *adminHandler) retryWebhook(c *gin.Context) {
	ctx := c.Request.Context()
	claims, ok := middleware.ClaimsFrom(c)
	if !ok {
		// Bug penyusunan route, bukan kesalahan client: Auth belum dipasang.
		logger.FromContext(ctx).Error("retry webhook used without Auth")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	webhookID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		writeError(c, http.StatusBadRequest, codeValidationError, "ID webhook harus UUID")
		return
	}

	webhook, err := h.admin.RetryWebhook(ctx, admin.RetryWebhookInput{AdminUserID: claims.UserID, WebhookID: webhookID})
	switch {
	case err == nil:
	case errors.Is(err, domain.ErrWebhookNotFound):
		writeError(c, http.StatusNotFound, codeWebhookNotFound, "Webhook tidak ditemukan")
		return
	case errors.Is(err, domain.ErrWebhookNotRetryable):
		writeError(c, http.StatusConflict, codeWebhookNotRetryable, "Hanya webhook berstatus failed yang bisa dikirim ulang")
		return
	default:
		writeAdminError(c, err, "retry webhook failed")
		return
	}

	// Jejak audit: siapa mengirim ulang event mana. Info, bukan debug, supaya selalu tercatat.
	logger.FromContext(ctx).Info("admin scheduled webhook retry",
		zap.String("admin_id", claims.UserID.String()),
		zap.String("webhook_id", webhook.ID.String()),
		zap.Int("attempt_count", webhook.AttemptCount))
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, newAdminWebhookResponse(webhook))
}
