-- name: CreatePaymentRequest :one
-- expires_at dihitung dari now() yang sama dengan created_at (seperti topups), jadi masa berlaku
-- tepat expires_in_seconds walaupun jam server aplikasi dan jam database berbeda sedikit.
INSERT INTO payment_requests (merchant_id, amount, description, callback_url, expires_at)
VALUES (
    @merchant_id,
    @amount,
    @description,
    @callback_url,
    now() + make_interval(secs => @expires_in_seconds::bigint)
)
RETURNING *;
