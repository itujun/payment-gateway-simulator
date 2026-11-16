package ratelimit

import (
	"testing"
	"time"
)

func TestRule_Validate(t *testing.T) {
	tests := []struct {
		name    string
		rule    Rule
		wantErr bool
	}{
		{name: "valid", rule: Rule{Name: "login-ip", Limit: 10, Period: time.Minute}},
		{name: "name with digits", rule: Rule{Name: "auth2", Limit: 1, Period: time.Second}},
		{name: "empty name", rule: Rule{Limit: 10, Period: time.Minute}, wantErr: true},
		{name: "uppercase name", rule: Rule{Name: "Login", Limit: 10, Period: time.Minute}, wantErr: true},
		{name: "name with colon", rule: Rule{Name: "login:ip", Limit: 10, Period: time.Minute}, wantErr: true},
		{name: "name starting with digit", rule: Rule{Name: "1login", Limit: 10, Period: time.Minute}, wantErr: true},
		{name: "zero limit", rule: Rule{Name: "login", Period: time.Minute}, wantErr: true},
		{name: "negative limit", rule: Rule{Name: "login", Limit: -1, Period: time.Minute}, wantErr: true},
		{name: "zero period", rule: Rule{Name: "login", Limit: 10}, wantErr: true},
		{name: "negative period", rule: Rule{Name: "login", Limit: 10, Period: -time.Second}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.rule.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
