package redis

import (
	"context"
	"fmt"
	"strings"

	goredis "github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// SetLogger mengarahkan log internal go-redis (koneksi putus, pool gagal dial, dsb.) ke zap, supaya
// semua log aplikasi berbentuk JSON yang sama. Bawaannya mencetak teks biasa ke stderr. Pengaturan
// ini global untuk seluruh proses (aturan go-redis), jadi cukup dipanggil sekali di main.go.
func SetLogger(log *zap.Logger) {
	goredis.SetLogger(zapLogging{log: log.With(zap.String("component", "go-redis"))})
}

// zapLogging memenuhi interface logging go-redis. go-redis hanya menulis log untuk keadaan
// bermasalah dan tidak memberi level, jadi semuanya dicatat warn.
type zapLogging struct {
	log *zap.Logger
}

func (l zapLogging) Printf(_ context.Context, format string, v ...any) {
	l.log.Warn(strings.TrimSpace(fmt.Sprintf(format, v...)))
}
