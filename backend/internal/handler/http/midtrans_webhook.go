package httphandler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/wallet"
	"go.uber.org/zap"
)

// notification menangani POST /api/v1/webhooks/midtrans: notifikasi pembayaran dari server
// Midtrans. Route publik: keasliannya dijaga signature, bukan access token.
//
// Midtrans mengirim ulang selama jawabannya bukan 2xx. Karena itu:
//
//   - 2xx untuk semua hasil yang tidak berubah bila diulang: berhasil diterapkan, notifikasi
//     ganda, masih pending, dan anomali (dicatat log error untuk diperiksa manusia).
//
//   - non-2xx hanya bila mengulang bisa menolong atau notifikasi bukan dari Midtrans: body rusak
//     (400), signature salah (401), order tidak dikenal (404), Midtrans gagal ditanya (502),
//     dan kesalahan server termasuk pembayaran sukses yang belum bisa dikredit (500).
//
//     @Summary		Receive a Midtrans payment notification
//     @Description	Called by Midtrans servers, not by users. The body is Midtrans' HTTP notification; it is verified with
//     @Description	signature_key = SHA512(order_id + status_code + gross_amount + server key), then the payment status is read again
//     @Description	from Midtrans' status API. Returns 200 for anything a retry would not change (applied, duplicate, still pending,
//     @Description	or an anomaly that is logged for review), and a non-2xx status when Midtrans should retry or the notification is not genuine.
//     @Description	The route only exists when Midtrans is configured (otherwise 404 NOT_FOUND).
//     @Tags			webhooks
//     @Accept			json
//     @Param			request	body	object	true	"Midtrans HTTP notification (order_id, status_code, gross_amount, signature_key, ...)"
//     @Success		200		"Notification handled"
//     @Failure		400		{object}	apierror.Response	"INVALID_REQUEST"
//     @Failure		401		{object}	apierror.Response	"INVALID_SIGNATURE"
//     @Failure		404		{object}	apierror.Response	"TOPUP_NOT_FOUND, or NOT_FOUND (Midtrans is not configured)"
//     @Failure		413		{object}	apierror.Response	"PAYLOAD_TOO_LARGE"
//     @Failure		500		{object}	apierror.Response	"INTERNAL_ERROR"
//     @Failure		502		{object}	apierror.Response	"PAYMENT_GATEWAY_ERROR (Midtrans status API failed; Midtrans retries the notification)"
//     @Router			/webhooks/midtrans [post]
func (h *topupHandler) notification(c *gin.Context) {
	body, ok := readBody(c)
	if !ok {
		return
	}
	result, err := h.topups.HandleNotification(c.Request.Context(), body)
	log := logger.FromContext(c.Request.Context())
	if result.Topup.OrderID != "" {
		log = log.With(zap.String("order_id", result.Topup.OrderID))
	}
	if result.Status.GatewayStatus != "" {
		log = log.With(zap.String("gateway_status", result.Status.GatewayStatus))
	}

	switch {
	case err == nil:
		log.Info("midtrans notification handled",
			zap.String("topup_status", string(result.Topup.Status)), zap.Bool("applied", result.Applied))
		c.Status(http.StatusOK)
	case errors.Is(err, wallet.ErrPaymentAnomaly):
		// Mengulang tidak mengubah hasilnya: dijawab sukses supaya Midtrans berhenti mengirim,
		// tapi dicatat error karena mungkin ada uang yang sudah berpindah.
		log.Error("midtrans notification not applied", zap.Error(err))
		c.Status(http.StatusOK)
	case errors.Is(err, domain.ErrInvalidNotification):
		log.Warn("midtrans notification rejected: invalid body", zap.Error(err))
		writeError(c, http.StatusBadRequest, codeInvalidRequest, "Notifikasi tidak valid")
	case errors.Is(err, domain.ErrInvalidNotificationSignature):
		// Bukan dari Midtrans, atau isinya diubah. Body tidak ikut dicatat.
		log.Warn("midtrans notification rejected: invalid signature", zap.Error(err))
		writeError(c, http.StatusUnauthorized, codeInvalidSignature, "Signature notifikasi tidak valid")
	case errors.Is(err, domain.ErrTopupNotFound):
		log.Warn("midtrans notification for unknown order", zap.Error(err))
		writeError(c, http.StatusNotFound, codeTopupNotFound, "Top-up tidak ditemukan")
	case errors.Is(err, domain.ErrPaymentGatewayUnavailable), errors.Is(err, domain.ErrPaymentNotFound):
		log.Error("midtrans notification: payment status unavailable", zap.Error(err))
		writeError(c, http.StatusBadGateway, codePaymentGateway, "Status pembayaran belum bisa dipastikan")
	default:
		log.Error("midtrans notification failed", zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
	}
}
