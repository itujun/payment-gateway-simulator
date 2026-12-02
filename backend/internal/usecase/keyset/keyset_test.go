package keyset

import (
	"encoding/base64"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// Cursor harus mengembalikan posisi yang sama persis, termasuk mikrodetik dari PostgreSQL.
// Satu mikrodetik hilang berarti baris bisa terlewat atau muncul dua kali.
func TestEncodeDecode_RoundTrip(t *testing.T) {
	wib := time.FixedZone("WIB", 7*60*60)
	want := domain.Cursor{CreatedAt: time.Date(2026, 11, 26, 10, 0, 0, 123456000, wib), ID: uuid.New()}

	encoded := Encode(want)
	got, err := Decode(encoded)
	if err != nil {
		t.Fatalf("Decode(%q): %v", encoded, err)
	}
	if !got.CreatedAt.Equal(want.CreatedAt) || got.ID != want.ID {
		t.Errorf("round trip = %+v, want %+v", got, want)
	}
	// Aman ditaruh di query string tanpa escape.
	if escaped := url.QueryEscape(encoded); escaped != encoded {
		t.Errorf("cursor %q needs URL escaping (%q)", encoded, escaped)
	}
}

func TestParseCursor(t *testing.T) {
	b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	valid := domain.Cursor{CreatedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), ID: uuid.New()}

	if got, err := ParseCursor(""); got != nil || err != nil {
		t.Errorf(`ParseCursor("") = %v, %v, want nil, nil (first page)`, got, err)
	}
	if got, err := ParseCursor(Encode(valid)); err != nil || got == nil || got.ID != valid.ID {
		t.Errorf("ParseCursor(valid) = %v, %v, want %+v", got, err, valid)
	}
	for name, raw := range map[string]string{
		"not base64":        "!!!",
		"without separator": b64("2026-11-01T00:00:00Z"),
		"bad time":          b64("kemarin_" + uuid.NewString()),
		"bad id":            b64("2026-11-01T00:00:00Z_abc"),
		"padded base64":     base64.URLEncoding.EncodeToString([]byte("2026-11-01T00:00:00Z_" + uuid.NewString() + "x")),
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := ParseCursor(raw); !errors.Is(err, domain.ErrInvalidCursor) || got != nil {
				t.Errorf("ParseCursor(%q) = %v, %v, want nil, ErrInvalidCursor", raw, got, err)
			}
		})
	}
}

func TestParseLimit(t *testing.T) {
	for raw, want := range map[string]int{"": DefaultLimit, "1": 1, "100": MaxLimit, "+20": 20, "020": 20} {
		if got, err := ParseLimit(raw); got != want || err != nil {
			t.Errorf("ParseLimit(%q) = %d, %v, want %d", raw, got, err, want)
		}
	}
	for _, raw := range []string{"0", "101", "-1", "20.5", "1e2", " 20", "all"} {
		if got, err := ParseLimit(raw); !errors.Is(err, domain.ErrInvalidPageLimit) || got != 0 {
			t.Errorf("ParseLimit(%q) = %d, %v, want 0, ErrInvalidPageLimit", raw, got, err)
		}
	}
}

func TestPage(t *testing.T) {
	type row struct {
		at time.Time
		id uuid.UUID
	}
	start := time.Date(2026, 11, 26, 3, 0, 0, 0, time.UTC)
	rows := make([]row, 4)
	for i := range rows {
		rows[i] = row{at: start.Add(-time.Duration(i) * time.Minute), id: uuid.New()}
	}
	position := func(r row) domain.Cursor { return domain.Cursor{CreatedAt: r.at, ID: r.id} }

	tests := []struct {
		name     string
		rows     int // baris dari repository, yang diminta dengan limit + 1
		wantRows int
		wantNext bool
	}{
		{"more rows than the page", 4, 3, true},
		{"exactly one page", 3, 3, false},
		{"partial page", 1, 1, false},
		{"no rows", 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, next := Page(rows[:tt.rows], 3, position)
			if len(got) != tt.wantRows {
				t.Fatalf("got %d rows, want %d", len(got), tt.wantRows)
			}
			if !tt.wantNext {
				if next != "" {
					t.Errorf("next = %q, want empty (last page)", next)
				}
				return
			}
			// Cursor = posisi baris terakhir yang DIKEMBALIKAN, bukan baris tambahan.
			cursor, err := Decode(next)
			if err != nil || cursor.ID != rows[2].id || !cursor.CreatedAt.Equal(rows[2].at) {
				t.Errorf("next = %+v, %v, want the position of row 2", cursor, err)
			}
		})
	}
}
