package domain

import "testing"

func TestTransactionType(t *testing.T) {
	tests := []struct {
		typ        TransactionType
		wantValid  bool
		wantCredit bool
	}{
		{TransactionTopup, true, true},
		{TransactionTopupSimulated, true, true},
		{TransactionTransferIn, true, true},
		{TransactionTransferOut, true, false},
		{TransactionPaymentIn, true, true},
		{TransactionPaymentOut, true, false},
		{TransactionRefundIn, true, true},
		{TransactionRefundOut, true, false},
		{"", false, false},
		{"Topup", false, false},
		{"withdrawal", false, false},
	}

	for _, tt := range tests {
		t.Run(string(tt.typ), func(t *testing.T) {
			if got := tt.typ.Valid(); got != tt.wantValid {
				t.Errorf("TransactionType(%q).Valid() = %v, want %v", tt.typ, got, tt.wantValid)
			}
			if got := tt.typ.IsCredit(); got != tt.wantCredit {
				t.Errorf("TransactionType(%q).IsCredit() = %v, want %v", tt.typ, got, tt.wantCredit)
			}
		})
	}
}
