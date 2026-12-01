package domain

import "errors"

// ErrWebhookTargetInvalid berarti tujuan webhook tidak akan pernah bisa dikirimi: URL rusak, skema
// bukan http/https, atau alamatnya diblokir perlindungan SSRF (localhost, IP privat, metadata
// cloud). Mengulang tidak menolong, jadi pengiriman dianggap gagal permanen tanpa retry (T2.7).
var ErrWebhookTargetInvalid = errors.New("webhook target invalid")
