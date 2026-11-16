// Package ratelimit membatasi jumlah request per subjek (IP, user, atau email) dengan
// algoritma GCRA dari redis_rate. Hitungannya disimpan di Redis, jadi semua instance API
// berbagi jatah yang sama.
package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/go-redis/redis_rate/v10"
	goredis "github.com/redis/go-redis/v9"
)

// Rule adalah satu aturan jatah: paling banyak Limit request per Period untuk setiap subjek.
// Name menjadi bagian key Redis, jadi dua route dengan rule bernama sama berbagi hitungan.
type Rule struct {
	Name   string
	Limit  int
	Period time.Duration
}

// validRuleName menjaga key Redis tetap rapi: huruf kecil, angka, dan tanda hubung.
// Titik dua dilarang karena dipakai sebagai pemisah nama rule dan subjek.
var validRuleName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// Validate memeriksa rule. Rule yang salah adalah bug penyusunan route, bukan input client.
func (r Rule) Validate() error {
	var errs []error
	if !validRuleName.MatchString(r.Name) {
		errs = append(errs, fmt.Errorf("rule name %q must match %s", r.Name, validRuleName))
	}
	if r.Limit <= 0 {
		errs = append(errs, fmt.Errorf("rule %q: limit must be positive, got %d", r.Name, r.Limit))
	}
	if r.Period <= 0 {
		errs = append(errs, fmt.Errorf("rule %q: period must be positive, got %s", r.Name, r.Period))
	}
	return errors.Join(errs...)
}

// Result adalah keputusan untuk satu request.
type Result struct {
	Allowed bool
	// RetryAfter adalah waktu tunggu sampai request berikutnya diizinkan.
	// Hanya bermakna bila Allowed false.
	RetryAfter time.Duration
}

// Limiter menghitung request di Redis.
type Limiter struct {
	limiter *redis_rate.Limiter
}

// NewLimiter membuat Limiter dari client Redis yang sudah terhubung.
func NewLimiter(client *goredis.Client) *Limiter {
	return &Limiter{limiter: redis_rate.NewLimiter(client)}
}

// Allow mencatat satu request dari subject, lalu memutuskan apakah masih dalam jatah rule.
func (l *Limiter) Allow(ctx context.Context, rule Rule, subject string) (Result, error) {
	// Burst sama dengan Limit: jatah penuh boleh dipakai sekaligus, lalu terisi lagi
	// sedikit demi sedikit, satu request setiap Period/Limit.
	limit := redis_rate.Limit{Rate: rule.Limit, Burst: rule.Limit, Period: rule.Period}
	result, err := l.limiter.Allow(ctx, rule.Name+":"+subject, limit)
	if err != nil {
		return Result{}, fmt.Errorf("rate limit %s: %w", rule.Name, err)
	}
	return Result{Allowed: result.Allowed > 0, RetryAfter: result.RetryAfter}, nil
}
