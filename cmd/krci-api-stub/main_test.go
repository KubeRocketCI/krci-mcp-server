package main

import "testing"

func TestTheListenAddressIsALoopbackIPAddress(t *testing.T) {
	t.Parallel()

	tests := []struct {
		address string
		wantErr bool
	}{
		{"127.0.0.1:8787", false},
		{"[::1]:8787", false},
		{"0.0.0.0:8787", true},
		{":8787", true},
		{"192.0.2.10:8787", true},
		{"localhost:8787", true},
		{"127.0.0.1", true},
	}

	for _, tt := range tests {
		t.Run(tt.address, func(t *testing.T) {
			t.Parallel()

			if err := loopback(tt.address); (err != nil) != tt.wantErr {
				t.Errorf("loopback(%q) = %v, want an error: %v", tt.address, err, tt.wantErr)
			}
		})
	}
}
