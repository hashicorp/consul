package register

import (
	"testing"
	"github.com/stretchr/testify/assert"
)

func TestValidateServiceAddressWithPortCheck(t *testing.T) {
	tests := []struct {
		name       string
		addr       string
		allowPort  bool
		expectedErr string
	}{
		{
			name:       "valid IP",
			addr:       "127.0.0.1",
			allowPort:  false,
			expectedErr: "",
		},
		{
			name:       "valid hostname",
			addr:       "localhost",
			allowPort:  false,
			expectedErr: "",
		},
		{
			name:       "valid scheme inclusive address",
			addr:       "https://foo.example.org",
			allowPort:  false,
			expectedErr: "",
		},
		{
			name:       "valid scheme inclusive address with path",
			addr:       "https://foo.example.org/path",
			allowPort:  false,
			expectedErr: "",
		},
		{
			name:       "address with port rejected",
			addr:       "127.0.0.1:8080",
			allowPort:  false,
			expectedErr: "address should not contain port",
		},
		{
			name:       "address with port allowed",
			addr:       "127.0.0.1:8080",
			allowPort:  true,
			expectedErr: "",
		},
		{
			name:       "hostname with port rejected",
			addr:       "localhost:8080",
			allowPort:  false,
			expectedErr: "address should not contain port",
		},
		{
			name:       "malformed IP",
			addr:       "127.0.0.1.1",
			allowPort:  false,
			expectedErr: "malformed IP address: 127.0.0.1.1",
		},
		{
			name:       "IPv6 address",
			addr:       "[::1]",
			allowPort:  false,
			expectedErr: "",
		},
		{
			name:       "IPv6 with port rejected",
			addr:       "[::1]:8080",
			allowPort:  false,
			expectedErr: "address should not contain port",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateServiceAddressWithPortCheck(tt.addr, tt.allowPort)
			if tt.expectedErr == "" {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tt.expectedErr)
			}
		})
	}
}
