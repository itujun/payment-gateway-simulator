package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/auth"
)

func TestParseInput(t *testing.T) {
	tests := []struct {
		name         string
		stdin        string
		wantPassword string
	}{
		{name: "newline", stdin: "rahasia123\n", wantPassword: "rahasia123"},
		{name: "windows newline", stdin: "rahasia123\r\n", wantPassword: "rahasia123"},
		{name: "without newline", stdin: "rahasia123", wantPassword: "rahasia123"},
		{name: "spaces kept", stdin: " kata sandi 1 \n", wantPassword: " kata sandi 1 "},
		{name: "only first line", stdin: "rahasia123\nbaris-lain\n", wantPassword: "rahasia123"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in, err := parseInput([]string{"-email", "admin@paywaysim.id"}, strings.NewReader(tt.stdin))
			if err != nil {
				t.Fatalf("parseInput: %v", err)
			}
			if in.email != "admin@paywaysim.id" || in.password != tt.wantPassword {
				t.Errorf("input = %+v, want email admin@paywaysim.id and password %q", in, tt.wantPassword)
			}
		})
	}
}

func TestParseInput_Rejects(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		stdin   string
		wantMsg string
	}{
		{name: "missing email", args: nil, stdin: "rahasia123\n", wantMsg: "flag -email wajib diisi"},
		{name: "empty email", args: []string{"-email", ""}, stdin: "rahasia123\n", wantMsg: "flag -email wajib diisi"},
		{name: "unknown flag", args: []string{"-mail", "admin@paywaysim.id"}, stdin: "rahasia123\n", wantMsg: "flag provided but not defined"},
		{name: "password as argument", args: []string{"-email", "admin@paywaysim.id", "rahasia123"}, stdin: "", wantMsg: "password dikirim lewat stdin, bukan argumen"},
		{name: "empty stdin", args: []string{"-email", "admin@paywaysim.id"}, stdin: "", wantMsg: "password wajib dikirim lewat stdin"},
		{name: "empty first line", args: []string{"-email", "admin@paywaysim.id"}, stdin: "\nrahasia123\n", wantMsg: "password wajib dikirim lewat stdin"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseInput(tt.args, strings.NewReader(tt.stdin))
			if err == nil || !strings.Contains(err.Error(), tt.wantMsg) {
				t.Fatalf("err = %v, want message containing %q", err, tt.wantMsg)
			}
			if !strings.Contains(err.Error(), "cara pakai") {
				t.Errorf("err = %v, want the usage line", err)
			}
			// Password yang salah ditaruh di argumen tidak boleh dicetak ulang ke terminal atau log.
			if strings.Contains(err.Error(), "rahasia123") {
				t.Errorf("err = %v, must not contain the password", err)
			}
		})
	}
}

func TestParseInput_ReadError(t *testing.T) {
	readErr := errors.New("stdin broken")
	_, err := parseInput([]string{"-email", "admin@paywaysim.id"}, iotest.ErrReader(readErr))
	if !errors.Is(err, readErr) {
		t.Errorf("err = %v, want the read error", err)
	}
}

// fakeRegistrar mencatat argumen dan mengembalikan err yang disiapkan.
type fakeRegistrar struct {
	email, password string
	err             error
}

func (f *fakeRegistrar) Register(_ context.Context, email, password string) (domain.User, error) {
	f.email, f.password = email, password
	if f.err != nil {
		return domain.User{}, f.err
	}
	return domain.User{ID: uuid.MustParse("019a0000-0000-7000-8000-000000000001"), Email: email, Role: domain.RoleAdmin}, nil
}

func TestCreateAdmin(t *testing.T) {
	registrar := &fakeRegistrar{}
	var out bytes.Buffer

	err := createAdmin(context.Background(), registrar, adminInput{email: "admin@paywaysim.id", password: "rahasia123"}, &out)
	if err != nil {
		t.Fatalf("createAdmin: %v", err)
	}
	if registrar.email != "admin@paywaysim.id" || registrar.password != "rahasia123" {
		t.Errorf("registrar got %q / %q, want the input as is", registrar.email, registrar.password)
	}
	if want := "admin dibuat: admin@paywaysim.id (019a0000-0000-7000-8000-000000000001)\n"; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
}

func TestCreateAdmin_Errors(t *testing.T) {
	dbErr := errors.New("connection refused")
	tests := []struct {
		name    string
		err     error
		wantMsg string
	}{
		{name: "invalid email", err: auth.ErrInvalidEmail, wantMsg: "email tidak valid"},
		{name: "weak password", err: auth.ErrInvalidPassword, wantMsg: "password harus 8-128 karakter"},
		{name: "duplicate email", err: domain.ErrEmailAlreadyExists, wantMsg: "email admin@paywaysim.id sudah terdaftar"},
		{name: "database error", err: dbErr, wantMsg: "create admin: connection refused"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			in := adminInput{email: "admin@paywaysim.id", password: "rahasia123"}

			err := createAdmin(context.Background(), &fakeRegistrar{err: tt.err}, in, &out)
			if !errors.Is(err, tt.err) || !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("err = %v, want %v with message containing %q", err, tt.err, tt.wantMsg)
			}
			if strings.Contains(err.Error(), "rahasia123") {
				t.Errorf("err = %v, must not contain the password", err)
			}
			if out.Len() != 0 {
				t.Errorf("output = %q, want nothing on failure", out.String())
			}
		})
	}
}
