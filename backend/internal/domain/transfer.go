package domain

import (
	"time"

	"github.com/google/uuid"
)

// TransferRequest adalah perintah memindahkan saldo antar wallet user (transfer P2P).
type TransferRequest struct {
	// SenderUserID selalu dari access token, bukan dari body request, jadi user hanya bisa
	// mengirim dari wallet-nya sendiri.
	SenderUserID      uuid.UUID
	RecipientWalletID uuid.UUID
	Amount            Money
	// ReferenceID menandai satu niat transfer (dibuat dari Idempotency-Key). Transfer dengan
	// ReferenceID yang sama tidak pernah dijalankan dua kali.
	ReferenceID uuid.UUID
}

// Transfer adalah transfer P2P yang sudah tercatat di ledger.
type Transfer struct {
	ReferenceID       uuid.UUID
	SenderWalletID    uuid.UUID
	RecipientWalletID uuid.UUID
	Amount            Money
	// SenderBalanceAfter adalah saldo pengirim tepat setelah transfer. Saldo penerima sengaja
	// tidak ada di sini: pengirim tidak berhak tahu saldo orang lain.
	SenderBalanceAfter Money
	CreatedAt          time.Time
}
