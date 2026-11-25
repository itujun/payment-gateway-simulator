package domain

import (
	"time"

	"github.com/google/uuid"
)

// SimulatedTopupRequest adalah perintah menambah saldo wallet user tanpa pembayaran (top-up simulasi).
// Ini jalur cadangan demo bila Midtrans Sandbox bermasalah, hanya ada bila ENABLE_SIMULATED_TOPUP=true.
type SimulatedTopupRequest struct {
	// UserID selalu dari access token, jadi user hanya bisa mengisi wallet-nya sendiri.
	UserID uuid.UUID
	Amount Money
	// ReferenceID menandai satu niat top-up (dibuat dari Idempotency-Key). Top-up dengan
	// ReferenceID yang sama tidak pernah menambah saldo dua kali.
	ReferenceID uuid.UUID
}

// SimulatedTopup adalah top-up simulasi yang sudah tercatat di ledger (jenis topup_simulated).
type SimulatedTopup struct {
	ReferenceID  uuid.UUID
	WalletID     uuid.UUID
	Amount       Money
	BalanceAfter Money
	CreatedAt    time.Time
}
