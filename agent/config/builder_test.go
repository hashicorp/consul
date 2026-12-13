// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/agent/structs"
	"github.com/hashicorp/consul/types"
)

func TestLoad(t *testing.T) {
	// Basically just testing that injection of the extra
	// source works.
	devMode := true
	builderOpts := LoadOpts{
		// putting this in dev mode so that the config validates
		// without having to specify a data directory
		DevMode: &devMode,
		DefaultConfig: FileSource{
			Name:   "test",
			Format: "hcl",
			Data:   `node_name = "hobbiton"`,
		},
		Overrides: []Source{
			FileSource{
				Name:   "overrides",
				Format: "json",
				Data:   `{"check_reap_interval": "1ms"}`,
			},
		},
	}

	result, err := Load(builderOpts)
	require.NoError(t, err)
	require.Empty(t, result.Warnings)
	cfg := result.RuntimeConfig
	require.NotNil(t, cfg)
	require.Equal(t, "hobbiton", cfg.NodeName)
	require.Equal(t, 1*time.Millisecond, cfg.CheckReapInterval)
	require.Equal(t, DefaultHTTPMaxRequestBodySize, cfg.HTTPMaxRequestBodySize)
}

func TestLoad_HTTPMaxRequestBodySizeMustBePositive(t *testing.T) {
	devMode := true
	_, err := Load(LoadOpts{
		DevMode: &devMode,
		HCL:     []string{"limits { http_max_request_body_size = 0 }"},
	})
	require.ErrorContains(t, err, "limits.http_max_request_body_size must be strictly positive")
}

func TestShouldParseFile(t *testing.T) {
	var testcases = []struct {
		filename     string
		configFormat string
		expected     bool
	}{
		{filename: "config.json", expected: true},
		{filename: "config.hcl", expected: true},
		{filename: "config", configFormat: "hcl", expected: true},
		{filename: "config.js", configFormat: "json", expected: true},
		{filename: "config.yaml", expected: false},
	}

	for _, tc := range testcases {
		name := fmt.Sprintf("filename=%s, format=%s", tc.filename, tc.configFormat)
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.expected, shouldParseFile(tc.filename, tc.configFormat))
		})
	}
}

func TestNewBuilder_PopulatesSourcesFromConfigFiles(t *testing.T) {
	path, err := os.MkdirTemp("", t.Name())
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(path) })

	subpath := filepath.Join(path, "sub")
	err = os.Mkdir(subpath, 0755)
	require.NoError(t, err)

	for _, dir := range []string{path, subpath} {
		err = os.WriteFile(filepath.Join(dir, "a.hcl"), []byte("content a"), 0644)
		require.NoError(t, err)

		err = os.WriteFile(filepath.Join(dir, "b.json"), []byte("content b"), 0644)
		require.NoError(t, err)

		err = os.WriteFile(filepath.Join(dir, "c.yaml"), []byte("content c"), 0644)
		require.NoError(t, err)
	}
	paths := []string{
		filepath.Join(path, "a.hcl"),
		filepath.Join(path, "b.json"),
		filepath.Join(path, "c.yaml"),
	}

	t.Run("fail on unknown files", func(t *testing.T) {
		_, err := newBuilder(LoadOpts{ConfigFiles: append(paths, subpath)})
		require.Error(t, err)
	})

	t.Run("skip on unknown files in dir", func(t *testing.T) {
		b, err := newBuilder(LoadOpts{ConfigFiles: []string{subpath}})
		require.NoError(t, err)

		expected := []Source{
			FileSource{Name: filepath.Join(subpath, "a.hcl"), Format: "hcl", Data: "content a"},
			FileSource{Name: filepath.Join(subpath, "b.json"), Format: "json", Data: "content b"},
		}
		require.Equal(t, expected, b.Sources)
		require.Len(t, b.Warnings, 1)
	})

	t.Run("force config format", func(t *testing.T) {
		b, err := newBuilder(LoadOpts{ConfigFiles: append(paths, subpath), ConfigFormat: "hcl"})
		require.NoError(t, err)

		expected := []Source{
			FileSource{Name: paths[0], Format: "hcl", Data: "content a"},
			FileSource{Name: paths[1], Format: "hcl", Data: "content b"},
			FileSource{Name: paths[2], Format: "hcl", Data: "content c"},
			FileSource{Name: filepath.Join(subpath, "a.hcl"), Format: "hcl", Data: "content a"},
			FileSource{Name: filepath.Join(subpath, "b.json"), Format: "hcl", Data: "content b"},
			FileSource{Name: filepath.Join(subpath, "c.yaml"), Format: "hcl", Data: "content c"},
		}
		require.Equal(t, expected, b.Sources)
	})
}

func TestLoad_NodeName(t *testing.T) {
	type testCase struct {
		name         string
		nodeName     string
		expectedWarn string
	}

	fn := func(t *testing.T, tc testCase) {
		opts := LoadOpts{
			FlagValues: FlagValuesTarget{
				Config: Config{
					NodeName: pString(tc.nodeName),
					DataDir:  pString("dir"),
				},
			},
		}
		patchLoadOptsShims(&opts)
		result, err := Load(opts)
		require.NoError(t, err)
		require.Len(t, result.Warnings, 1)
		require.Contains(t, result.Warnings[0], tc.expectedWarn)
	}

	var testCases = []testCase{
		{
			name:         "invalid character - unicode",
			nodeName:     "🐼",
			expectedWarn: `Node name "🐼" will not be discoverable via DNS due to invalid characters`,
		},
		{
			name:         "invalid character - slash",
			nodeName:     "thing/other/ok",
			expectedWarn: `Node name "thing/other/ok" will not be discoverable via DNS due to invalid characters`,
		},
		{
			name:         "too long",
			nodeName:     strings.Repeat("a", 66),
			expectedWarn: "due to it being too long.",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			fn(t, tc)
		})
	}
}

func TestBuilder_unixPermissionsVal(t *testing.T) {

	b, _ := newBuilder(LoadOpts{
		FlagValues: FlagValuesTarget{
			Config: Config{
				NodeName: pString("foo"),
				DataDir:  pString("dir"),
			},
		},
	})

	goodmode := "666"
	badmode := "9666"

	patchLoadOptsShims(&b.opts)
	require.NoError(t, b.err)
	_ = b.unixPermissionsVal("local_bind_socket_mode", &goodmode)
	require.NoError(t, b.err)
	require.Len(t, b.Warnings, 0)

	_ = b.unixPermissionsVal("local_bind_socket_mode", &badmode)
	require.NotNil(t, b.err)
	require.Contains(t, b.err.Error(), "local_bind_socket_mode: invalid mode")
	require.Len(t, b.Warnings, 0)
}

func patchLoadOptsShims(opts *LoadOpts) {
	if opts.hostname == nil {
		opts.hostname = func() (string, error) {
			return "thehostname", nil
		}
	}
	if opts.getPrivateIPv4 == nil {
		opts.getPrivateIPv4 = func() ([]*net.IPAddr, error) {
			return []*net.IPAddr{ipAddr("10.0.0.1")}, nil
		}
	}
	if opts.getPublicIPv6 == nil {
		opts.getPublicIPv6 = func() ([]*net.IPAddr, error) {
			return []*net.IPAddr{ipAddr("dead:beef::1")}, nil
		}
	}
}

func TestLoad_HTTPMaxConnsPerClientExceedsRLimit(t *testing.T) {
	hcl := `
		limits{
			# We put a very high value to be sure to fail
			# This value is more than max on Windows as well
			http_max_conns_per_client = 16777217
		}`

	opts := LoadOpts{
		DefaultConfig: FileSource{
			Name:   "test",
			Format: "hcl",
			Data: `
		    ae_interval = "1m"
		    data_dir="/tmp/00000000001979"
			bind_addr = "127.0.0.1"
			advertise_addr = "127.0.0.1"
			datacenter = "dc1"
			bootstrap = true
			server = true
			node_id = "00000000001979"
			node_name = "Node-00000000001979"
		`,
		},
		HCL: []string{hcl},
	}

	_, err := Load(opts)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "but limits.http_max_conns_per_client: 16777217 needs at least 16777237")
}

func TestLoad_EmptyClientAddr(t *testing.T) {

	type testCase struct {
		name                   string
		clientAddr             *string
		expectedWarningMessage *string
	}

	fn := func(t *testing.T, tc testCase) {
		opts := LoadOpts{
			FlagValues: FlagValuesTarget{
				Config: Config{
					ClientAddr: tc.clientAddr,
					DataDir:    pString("dir"),
				},
			},
		}
		patchLoadOptsShims(&opts)
		result, err := Load(opts)
		require.NoError(t, err)
		if tc.expectedWarningMessage != nil {
			require.Len(t, result.Warnings, 1)
			require.Contains(t, result.Warnings[0], *tc.expectedWarningMessage)
		}
	}

	var testCases = []testCase{
		{
			name:                   "empty string",
			clientAddr:             pString(""),
			expectedWarningMessage: pString("client_addr is empty, client services (DNS, HTTP, HTTPS, GRPC) will not be listening for connections"),
		},
		{
			name:                   "nil pointer",
			clientAddr:             nil, // defaults to 127.0.0.1
			expectedWarningMessage: nil, // expecting no warnings
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			fn(t, tc)
		})
	}
}

func TestBuilder_DurationVal_InvalidDuration(t *testing.T) {
	b := builder{}
	badDuration1 := "not-a-duration"
	badDuration2 := "also-not"
	b.durationVal("field1", &badDuration1)
	b.durationVal("field1", &badDuration2)

	require.Error(t, b.err)
	require.Contains(t, b.err.Error(), "2 errors")
	require.Contains(t, b.err.Error(), badDuration1)
	require.Contains(t, b.err.Error(), badDuration2)
}

func TestLoad_FederationStateAntiEntropySyncInterval_Valid(t *testing.T) {
	devMode := true
	opts := LoadOpts{
		DevMode: &devMode,
		Overrides: []Source{
			FileSource{
				Name:   "overrides",
				Format: "hcl",
				Data: `
				node_name = "test"
				data_dir = "dir"
				federation_state_anti_entropy_sync_interval = "250ms"
				`,
			},
		},
	}
	patchLoadOptsShims(&opts)

	result, err := Load(opts)
	require.NoError(t, err)
	require.NotNil(t, result.RuntimeConfig)
	require.Equal(t, 250*time.Millisecond, result.RuntimeConfig.FederationStateAntiEntropySyncInterval)
}

func TestLoad_FederationStateAntiEntropySyncInterval_Invalid(t *testing.T) {
	devMode := true
	opts := LoadOpts{
		DevMode: &devMode,
		Overrides: []Source{
			FileSource{
				Name:   "overrides",
				Format: "hcl",
				Data: `
				node_name = "test"
				data_dir = "dir"
				federation_state_anti_entropy_sync_interval = "not-a-duration"
				`,
			},
		},
	}
	patchLoadOptsShims(&opts)

	_, err := Load(opts)
	require.Error(t, err)
	require.Contains(t, err.Error(), "federation_state_anti_entropy_sync_interval")
	require.Contains(t, err.Error(), "invalid duration")
}

func TestBuilder_DurationValWithDefaultMin(t *testing.T) {
	b := builder{}

	// Attempt to validate that a duration of 10 hours will not error when the min val is 1 hour.
	dur := "10h0m0s"
	b.durationValWithDefaultMin("field2", &dur, 24*7*time.Hour, time.Hour)
	require.NoError(t, b.err)

	// Attempt to validate that a duration of 1 min will error when the min val is 1 hour.
	dur = "0h1m0s"
	b.durationValWithDefaultMin("field1", &dur, 24*7*time.Hour, time.Hour)
	require.Error(t, b.err)
	require.Contains(t, b.err.Error(), "1 error")
}

func TestBuilder_ServiceVal_MultiError(t *testing.T) {
	b := builder{}
	b.serviceVal(&ServiceDefinition{
		Meta:       map[string]string{"": "empty-key"},
		Port:       intPtr(12345),
		SocketPath: strPtr("/var/run/socket.sock"),
		Checks: []CheckDefinition{
			{Interval: strPtr("bad-interval")},
		},
		Weights: &ServiceWeights{Passing: intPtr(-1)},
	})
	require.Error(t, b.err)
	require.Contains(t, b.err.Error(), "4 errors")
	require.Contains(t, b.err.Error(), "bad-interval")
	require.Contains(t, b.err.Error(), "Key cannot be blank")
	require.Contains(t, b.err.Error(), "Invalid weight")
	require.Contains(t, b.err.Error(), "cannot have both socket path")
}

func TestBuilder_DurationVal_EdgeCases(t *testing.T) {
	testCases := []struct {
		name        string
		input       string
		expectError bool
		errorMsg    string
	}{
		{
			name:        "negative duration",
			input:       "-5s",
			expectError: false, // time.ParseDuration allows negative durations
		},
		{
			name:        "zero duration",
			input:       "0s",
			expectError: false,
		},
		{
			name:        "unparseable string - no unit",
			input:       "123",
			expectError: true,
			errorMsg:    "time: missing unit in duration",
		},
		{
			name:        "unparseable string - invalid unit",
			input:       "5x",
			expectError: true,
			errorMsg:    "unknown unit",
		},
		{
			name:        "unparseable string - empty",
			input:       "",
			expectError: true,
			errorMsg:    "invalid duration",
		},
		{
			name:        "unparseable string - just letters",
			input:       "abc",
			expectError: true,
			errorMsg:    "invalid duration",
		},
		{
			name:        "unparseable string - mixed invalid",
			input:       "5s10x",
			expectError: true,
			errorMsg:    "unknown unit",
		},
		{
			name:        "very large duration",
			input:       "8760h", // 1 year in hours
			expectError: false,
		},
		{
			name:        "fractional seconds",
			input:       "1.5s",
			expectError: false,
		},
		{
			name:        "complex valid duration",
			input:       "1h30m45s",
			expectError: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b := builder{}
			result := b.durationVal("test_field", &tc.input)

			if tc.expectError {
				require.Error(t, b.err)
				require.Contains(t, b.err.Error(), tc.errorMsg)
				require.Equal(t, time.Duration(0), result)
			} else {
				require.NoError(t, b.err)
				switch tc.input {
				case "-5s":
					require.Equal(t, -5*time.Second, result)
				case "0s":
					require.Equal(t, time.Duration(0), result)
				case "8760h":
					require.Equal(t, 8760*time.Hour, result)
				case "1.5s":
					require.Equal(t, 1500*time.Millisecond, result)
				case "1h30m45s":
					expected := time.Hour + 30*time.Minute + 45*time.Second
					require.Equal(t, expected, result)
				}
			}
		})
	}
}

func TestBuilder_DurationValWithDefaultMin_EdgeCases(t *testing.T) {
	testCases := []struct {
		name        string
		input       *string
		defaultVal  time.Duration
		minVal      time.Duration
		expectError bool
		errorMsg    string
	}{
		{
			name:        "nil input uses default",
			input:       nil,
			defaultVal:  10 * time.Second,
			minVal:      5 * time.Second,
			expectError: false,
		},
		{
			name:        "negative duration below minimum",
			input:       strPtr("-10s"),
			defaultVal:  10 * time.Second,
			minVal:      0,
			expectError: true,
			errorMsg:    "cannot be less than",
		},
		{
			name:        "zero duration below minimum",
			input:       strPtr("0s"),
			defaultVal:  10 * time.Second,
			minVal:      5 * time.Second,
			expectError: true,
			errorMsg:    "cannot be less than",
		},
		{
			name:        "valid duration above minimum",
			input:       strPtr("30s"),
			defaultVal:  10 * time.Second,
			minVal:      5 * time.Second,
			expectError: false,
		},
		{
			name:        "duration exactly at minimum",
			input:       strPtr("5s"),
			defaultVal:  10 * time.Second,
			minVal:      5 * time.Second,
			expectError: false,
		},
		{
			name:        "unparseable duration with minimum check",
			input:       strPtr("invalid"),
			defaultVal:  10 * time.Second,
			minVal:      5 * time.Second,
			expectError: true,
			errorMsg:    "invalid duration",
		},
		{
			name:        "very small duration below microsecond minimum",
			input:       strPtr("1ns"),
			defaultVal:  0,
			minVal:      time.Microsecond,
			expectError: true,
			errorMsg:    "cannot be less than",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b := builder{}
			result := b.durationValWithDefaultMin("test_field", tc.input, tc.defaultVal, tc.minVal)

			if tc.expectError {
				require.Error(t, b.err)
				require.Contains(t, b.err.Error(), tc.errorMsg)
			} else {
				require.NoError(t, b.err)
				if tc.input == nil {
					require.Equal(t, tc.defaultVal, result)
				} else if *tc.input == "30s" {
					require.Equal(t, 30*time.Second, result)
				} else if *tc.input == "5s" {
					require.Equal(t, 5*time.Second, result)
				}
			}
		})
	}
}

func TestBuilder_DurationValWithDefault_EdgeCases(t *testing.T) {
	testCases := []struct {
		name        string
		input       *string
		defaultVal  time.Duration
		expectError bool
		expected    time.Duration
	}{
		{
			name:        "nil input returns default",
			input:       nil,
			defaultVal:  15 * time.Minute,
			expectError: false,
			expected:    15 * time.Minute,
		},
		{
			name:        "empty string input",
			input:       strPtr(""),
			defaultVal:  15 * time.Minute,
			expectError: true,
			expected:    time.Duration(0),
		},
		{
			name:        "negative duration with default",
			input:       strPtr("-1h"),
			defaultVal:  15 * time.Minute,
			expectError: false,
			expected:    -time.Hour,
		},
		{
			name:        "zero duration overrides default",
			input:       strPtr("0s"),
			defaultVal:  15 * time.Minute,
			expectError: false,
			expected:    time.Duration(0),
		},
		{
			name:        "valid duration overrides default",
			input:       strPtr("2h30m"),
			defaultVal:  15 * time.Minute,
			expectError: false,
			expected:    2*time.Hour + 30*time.Minute,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b := builder{}
			result := b.durationValWithDefault("test_field", tc.input, tc.defaultVal)

			if tc.expectError {
				require.Error(t, b.err)
				require.Equal(t, time.Duration(0), result)
			} else {
				require.NoError(t, b.err)
				require.Equal(t, tc.expected, result)
			}
		})
	}
}

func TestBuilder_ServiceVal_with_Check(t *testing.T) {
	b := builder{}
	svc := b.serviceVal(&ServiceDefinition{
		Name: strPtr("unbound"),
		ID:   strPtr("unbound"),
		Port: intPtr(12345),
		Checks: []CheckDefinition{
			{
				Interval: strPtr("5s"),
				UDP:      strPtr("localhost:53"),
			},
		},
	})
	require.NoError(t, b.err)
	require.Equal(t, 1, len(svc.Checks))
	require.Equal(t, "localhost:53", svc.Checks[0].UDP)
}

func intPtr(v int) *int {
	return &v
}

func TestBuilder_tlsVersion(t *testing.T) {
	b := builder{}

	validTLSVersion := "TLSv1_3"
	b.tlsVersion("tls.defaults.tls_min_version", &validTLSVersion)

	deprecatedTLSVersion := "tls11"
	b.tlsVersion("tls.defaults.tls_min_version", &deprecatedTLSVersion)

	invalidTLSVersion := "tls9"
	b.tlsVersion("tls.defaults.tls_min_version", &invalidTLSVersion)

	require.Error(t, b.err)
	require.Contains(t, b.err.Error(), "2 errors")
	require.Contains(t, b.err.Error(), deprecatedTLSVersion)
	require.Contains(t, b.err.Error(), invalidTLSVersion)
}

func TestBuilder_WarnGRPCTLS(t *testing.T) {
	tests := []struct {
		name      string
		hcl       string
		expectErr bool
	}{
		{
			name:      "success",
			hcl:       ``,
			expectErr: false,
		},
		{
			name: "grpc_tls is disabled but explicitly defined",
			hcl: `
			ports { grpc_tls = -1 }
			tls { grpc { cert_file = "defined" }}
			`,
			// This behavior is a little strange, but it allows users
			// to setup TLS and disable the port if they wish.
			expectErr: false,
		},
		{
			name: "grpc is disabled",
			hcl: `
			ports { grpc = -1 }
			tls { grpc { cert_file = "defined" }}
			`,
			expectErr: false,
		},
		{
			name: "grpc_tls is undefined with default manual cert",
			hcl: `
			tls { defaults { cert_file = "defined" }}
			`,
			expectErr: true,
		},
		{
			name: "grpc_tls is undefined with manual cert",
			hcl: `
			tls { grpc { cert_file = "defined" }}
			`,
			expectErr: true,
		},
		{
			name: "grpc_tls is undefined with auto encrypt",
			hcl: `
			auto_encrypt { tls = true }
			tls { grpc { use_auto_cert = true }}
			`,
			expectErr: true,
		},
		{
			name: "grpc_tls is undefined with auto config",
			hcl: `
			auto_config { enabled = true }
			tls { grpc { use_auto_cert = true }}
			`,
			expectErr: true,
		},
	}
	for _, tc := range tests {
		// using dev mode skips the need for a data dir
		// and enables both grpc ports by default.
		devMode := true
		builderOpts := LoadOpts{
			DevMode: &devMode,
			Overrides: []Source{
				FileSource{
					Name:   "overrides",
					Format: "hcl",
					Data:   tc.hcl,
				},
			},
		}
		_, err := Load(builderOpts)
		if tc.expectErr {
			require.Error(t, err)
			require.Contains(t, err.Error(), "listener no longer supports TLS")
		} else {
			require.NoError(t, err)
		}
	}
}

func TestBuilder_tlsCipherSuites(t *testing.T) {
	b := builder{}

	validCipherSuites := strings.Join([]string{
		"TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256",
		"TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA",
		"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256",
		"TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA",
		"TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384",
		"TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256",
		"TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA",
		"TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256",
		"TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA",
		"TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384",
	}, ",")
	b.tlsCipherSuites("tls.defaults.tls_cipher_suites", &validCipherSuites, types.TLSv1_2)
	require.NoError(t, b.err)

	unsupportedCipherSuites := strings.Join([]string{
		"TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA256",
	}, ",")
	b.tlsCipherSuites("tls.defaults.tls_cipher_suites", &unsupportedCipherSuites, types.TLSv1_2)

	invalidCipherSuites := strings.Join([]string{
		"cipherX",
	}, ",")
	b.tlsCipherSuites("tls.defaults.tls_cipher_suites", &invalidCipherSuites, types.TLSv1_2)

	b.tlsCipherSuites("tls.defaults.tls_cipher_suites", &validCipherSuites, types.TLSv1_3)

	require.Error(t, b.err)
	require.Contains(t, b.err.Error(), "3 errors")
	require.Contains(t, b.err.Error(), unsupportedCipherSuites)
	require.Contains(t, b.err.Error(), invalidCipherSuites)
	require.Contains(t, b.err.Error(), "cipher suites are not configurable")
}

func TestBuilder_tlsECDHCurves(t *testing.T) {
	b := builder{}

	validCurves := strings.Join([]string{
		"X25519MLKEM768",
		"X25519",
		"P-256",
		"P-384",
		"P-521",
		"SecP256r1MLKEM768",
		"SecP384r1MLKEM1024",
	}, ",")
	got := b.tlsECDHCurves("tls.defaults.tls_ecdh_curves", &validCurves, types.TLSv1_2)
	require.NoError(t, b.err)
	require.Equal(t, []types.TLSECDHCurve{
		types.CurveX25519MLKEM768,
		types.CurveX25519,
		types.CurveP256,
		types.CurveP384,
		types.CurveP521,
		types.CurveSecP256r1MLKEM768,
		types.CurveSecP384r1MLKEM1024,
	}, got)

	// Valid with TLS 1.3
	got13 := b.tlsECDHCurves("tls.defaults.tls_ecdh_curves", &validCurves, types.TLSv1_3)
	require.NoError(t, b.err)
	require.Len(t, got13, 7)

	// Invalid curve name
	invalidCurves := "curveX,X25519"
	b.tlsECDHCurves("tls.defaults.tls_ecdh_curves", &invalidCurves, types.TLSv1_2)

	// Incompatible with legacy TLS version
	b.tlsECDHCurves("tls.defaults.tls_ecdh_curves", &validCurves, types.TLSv1_1)
	b.tlsECDHCurves("tls.defaults.tls_ecdh_curves", &validCurves, types.TLSv1_0)

	require.Error(t, b.err)
	require.Contains(t, b.err.Error(), "3 errors")
	require.Contains(t, b.err.Error(), "no matching Consul Agent TLS curve found for curveX")
	require.Contains(t, b.err.Error(), "ecdh_curves can only be configured when tls_min_version is 'TLSv1_2' or higher")
}

func TestBuilder_buildTLSConfig_ECDHCurves(t *testing.T) {
	strPtr := func(s string) *string { return &s }

	t.Run("defaults inherited and overridden", func(t *testing.T) {
		b := builder{}
		cfg := TLS{
			Defaults: TLSProtocolConfig{
				TLSMinVersion: strPtr("TLSv1_2"),
				TLSECDHCurves: strPtr("P-256,P-384"),
			},
			InternalRPC: TLSProtocolConfig{
				TLSECDHCurves: strPtr("X25519MLKEM768,X25519"),
			},
			HTTPS: TLSProtocolConfig{
				// inherits defaults
			},
		}

		res, err := b.buildTLSConfig(RuntimeConfig{}, cfg)
		require.NoError(t, err)
		require.Equal(t, []types.TLSECDHCurve{types.CurveX25519MLKEM768, types.CurveX25519}, res.InternalRPC.ECDHCurves)
		require.Equal(t, []types.TLSECDHCurve{types.CurveP256, types.CurveP384}, res.HTTPS.ECDHCurves)
		require.Equal(t, []types.TLSECDHCurve{types.CurveP256, types.CurveP384}, res.GRPC.ECDHCurves)
	})

	t.Run("auto injection when TLSv1_3 and curves unspecified", func(t *testing.T) {
		b := builder{}
		cfg := TLS{
			Defaults: TLSProtocolConfig{
				TLSMinVersion: strPtr("TLSv1_3"),
			},
			InternalRPC: TLSProtocolConfig{
				// inherits TLSv1_3 and gets auto-injected curves
			},
			HTTPS: TLSProtocolConfig{
				// explicit override curve
				TLSECDHCurves: strPtr("P-256"),
			},
		}

		res, err := b.buildTLSConfig(RuntimeConfig{}, cfg)
		require.NoError(t, err)
		pqcDefaults := []types.TLSECDHCurve{types.CurveX25519MLKEM768, types.CurveX25519, types.CurveP256}
		require.Equal(t, pqcDefaults, res.InternalRPC.ECDHCurves)
		require.Equal(t, pqcDefaults, res.GRPC.ECDHCurves)
		require.Equal(t, []types.TLSECDHCurve{types.CurveP256}, res.HTTPS.ECDHCurves)

		// The injected slice must not alias the package-level default.
		res.InternalRPC.ECDHCurves[0] = "mutated"
		require.Equal(t, pqcDefaults, types.DefaultConsulAgentPQCECDHCurves)
	})

	t.Run("safe omit curves on legacy override", func(t *testing.T) {
		b := builder{}
		cfg := TLS{
			Defaults: TLSProtocolConfig{
				TLSMinVersion: strPtr("TLSv1_2"),
				TLSECDHCurves: strPtr("X25519"),
			},
			HTTPS: TLSProtocolConfig{
				TLSMinVersion: strPtr("TLSv1_0"),
			},
		}

		res, err := b.buildTLSConfig(RuntimeConfig{}, cfg)
		require.NoError(t, err)
		require.Equal(t, []types.TLSECDHCurve{types.CurveX25519}, res.InternalRPC.ECDHCurves)
		require.Empty(t, res.HTTPS.ECDHCurves)
	})
}

func TestBuilder_parsePrefixFilter(t *testing.T) {
	t.Run("Check that 1.12 rpc metrics are parsed correctly.", func(t *testing.T) {
		type testCase struct {
			name                  string
			metricsPrefix         string
			prefixFilter          []string
			expectedAllowedPrefix []string
			expectedBlockedPrefix []string
		}

		var testCases = []testCase{
			{
				name:                  "no prefix filter",
				metricsPrefix:         "somePrefix",
				prefixFilter:          []string{},
				expectedAllowedPrefix: nil,
				expectedBlockedPrefix: []string{"somePrefix.rpc.server.call"},
			},
			{
				name:                  "operator enables 1.12 rpc metrics",
				metricsPrefix:         "somePrefix",
				prefixFilter:          []string{"+somePrefix.rpc.server.call"},
				expectedAllowedPrefix: []string{"somePrefix.rpc.server.call"},
				expectedBlockedPrefix: nil,
			},
			{
				name:                  "operator enables 1.12 rpc metrics",
				metricsPrefix:         "somePrefix",
				prefixFilter:          []string{"-somePrefix.rpc.server.call"},
				expectedAllowedPrefix: nil,
				expectedBlockedPrefix: []string{"somePrefix.rpc.server.call"},
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				b := builder{}
				telemetry := &Telemetry{
					MetricsPrefix: &tc.metricsPrefix,
					PrefixFilter:  tc.prefixFilter,
				}

				allowedPrefix, blockedPrefix := b.parsePrefixFilter(telemetry)

				require.Equal(t, tc.expectedAllowedPrefix, allowedPrefix)
				require.Equal(t, tc.expectedBlockedPrefix, blockedPrefix)
			})
		}
	})
}

func TestBuilder_CheckExperimentsInSecondaryDatacenters(t *testing.T) {

	type testcase struct {
		hcl       string
		expectErr bool
	}

	run := func(t *testing.T, tc testcase) {
		// using dev mode skips the need for a data dir
		devMode := true
		builderOpts := LoadOpts{
			DevMode: &devMode,
			Overrides: []Source{
				FileSource{
					Name:   "overrides",
					Format: "hcl",
					Data:   tc.hcl,
				},
			},
		}
		_, err := Load(builderOpts)
		if tc.expectErr {
			require.Error(t, err)
			require.Contains(t, err.Error(), "`experiments` cannot include")
		} else {
			require.NoError(t, err)
		}
	}

	const (
		primary   = `server = true primary_datacenter = "dc1" datacenter = "dc1" `
		secondary = `server = true primary_datacenter = "dc1" datacenter = "dc2" `
	)

	cases := map[string]testcase{
		"primary server no experiments": {
			hcl: primary + `experiments = []`,
		},
		"secondary server no experiments": {
			hcl: secondary + `experiments = []`,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			run(t, tc)
		})
	}
}

func TestBuilder_FeatureGatesBootstrap(t *testing.T) {
	t.Run("server accepts known feature", func(t *testing.T) {
		devMode := true
		result, err := Load(LoadOpts{
			DevMode: &devMode,
			HCL: []string{`
				feature_gates {
					bootstrap = { "api-gateway-upstream-routing" = true }
				}
			`},
		})
		require.NoError(t, err)
		require.Equal(t, map[string]bool{"api-gateway-upstream-routing": true}, result.RuntimeConfig.FeatureGatesBootstrap)
	})

	t.Run("client rejects bootstrap", func(t *testing.T) {
		devMode := false
		opts := LoadOpts{
			DevMode: &devMode,
			HCL: []string{`
				server = false
				data_dir = "/tmp/consul-feature-gates-client-test"
				feature_gates {
					bootstrap = { "api-gateway-upstream-routing" = true }
				}
			`},
		}
		patchLoadOptsShims(&opts)
		_, err := Load(opts)
		require.ErrorContains(t, err, "feature_gates.bootstrap requires server = true")
	})

	t.Run("rejects unknown feature", func(t *testing.T) {
		devMode := true
		_, err := Load(LoadOpts{
			DevMode: &devMode,
			HCL: []string{`
				feature_gates {
					bootstrap = { "not-registered" = true }
				}
			`},
		})
		require.ErrorContains(t, err, `feature_gates.bootstrap contains unknown feature "not-registered"`)
	})
}

func TestBuilder_DatacenterDNSCompatibleWarning(t *testing.T) {
	type testCase struct {
		name          string
		datacenter    string
		expectError   bool
		expectWarning bool
	}

	fn := func(t *testing.T, tc testCase) {
		opts := LoadOpts{
			FlagValues: FlagValuesTarget{
				Config: Config{
					Datacenter: pString(tc.datacenter),
					DataDir:    pString("dir"),
				},
			},
		}
		patchLoadOptsShims(&opts)
		result, err := Load(opts)

		if tc.expectError {
			require.Error(t, err)
			require.Contains(t, err.Error(), "datacenter can only contain lowercase alphanumeric, - or _ characters")
			return
		}

		require.NoError(t, err)

		warningFound := false
		expectedWarningSubstr := "will not be PKI X.509 compatible due to invalid characters"
		for _, warning := range result.Warnings {
			if strings.Contains(warning, expectedWarningSubstr) {
				warningFound = true
				break
			}
		}

		if tc.expectWarning {
			require.True(t, warningFound, "Expected warning about datacenter DNS compatibility but got none")
		} else {
			require.False(t, warningFound, "Got unexpected warning about datacenter DNS compatibility")
		}
	}

	var testCases = []testCase{
		{
			name:          "valid lowercase datacenter",
			datacenter:    "deecee1",
			expectError:   false,
			expectWarning: false,
		},
		{
			name:          "invalid excess characters",
			datacenter:    "asdfaasdfasdfasdfsdfasdfasdfasdfasdfasdfasdfasdfasdfasdfasdfasdfasdfasdfadd1",
			expectError:   false,
			expectWarning: true,
		},
		{
			name:          "valid lowercase datacenter",
			datacenter:    "deecee1",
			expectError:   false,
			expectWarning: false,
		},
		{
			name:          "valid with dash",
			datacenter:    "dc-west-1",
			expectError:   false,
			expectWarning: false,
		},
		{
			name:          "valid uppercase letters",
			datacenter:    "DEECEE1",
			expectError:   false, // Will not fail because config is lowercased before validation
			expectWarning: false, // Won't get to warning check
		},
		{
			name:          "invalid underscore",
			datacenter:    "dc_1",
			expectError:   false, // Passes basic validation since underscore is allowed
			expectWarning: true,  // But fails DNS compatibility check
		},
		{
			name:          "invalid starts with dash",
			datacenter:    "-dc1",
			expectError:   false, // Basic validation allows leading dash
			expectWarning: true,  // But DNS compatibility doesn't
		},
		{
			name:          "invalid ends with dash",
			datacenter:    "dc1-",
			expectError:   false, // Basic validation allows trailing dash
			expectWarning: true,  // But DNS compatibility doesn't
		},
		{
			name:          "invalid special characters",
			datacenter:    "dc@1",
			expectError:   true,  // Will fail basic validation
			expectWarning: false, // Won't get to warning check
		},
		{
			name:          "invalid space",
			datacenter:    "dc 1",
			expectError:   true,  // Will fail basic validation
			expectWarning: false, // Won't get to warning check
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			fn(t, tc)
		})
	}
}

// TestBuilder_serviceKindVal covers the agent-config `services { kind = ... }`
// mapping. An unrecognized kind silently degrades to "typical" rather than
// erroring, so a gateway kind missing from this switch would register as a plain
// service with no proxy behaviour and no warning.
func TestBuilder_serviceKindVal(t *testing.T) {
	b := &builder{}

	for _, kind := range []structs.ServiceKind{
		structs.ServiceKindConnectProxy,
		structs.ServiceKindMeshGateway,
		structs.ServiceKindTerminatingGateway,
		structs.ServiceKindIngressGateway,
		structs.ServiceKindAPIGateway,
		structs.ServiceKindInferenceGateway,
	} {
		t.Run(string(kind), func(t *testing.T) {
			s := string(kind)
			require.Equal(t, kind, b.serviceKindVal(&s))
		})
	}

	t.Run("nil is typical", func(t *testing.T) {
		require.Equal(t, structs.ServiceKindTypical, b.serviceKindVal(nil))
	})

	t.Run("unknown is typical", func(t *testing.T) {
		s := "not-a-kind"
		require.Equal(t, structs.ServiceKindTypical, b.serviceKindVal(&s))
	})
}

func TestLoad_BootstrapMeshECDHCurvesWithoutP256Warns(t *testing.T) {
	devMode := true
	result, err := Load(LoadOpts{
		DevMode: &devMode,
		HCL: []string{`
config_entries {
  bootstrap = [
    {
      kind = "mesh"
      tls {
        incoming {
          tls_min_version = "TLSv1_2"
          ecdh_curves     = ["X25519MLKEM768", "X25519"]
        }
        outgoing {
          tls_min_version = "TLSv1_2"
          ecdh_curves     = ["X25519MLKEM768", "X25519"]
        }
      }
    }
  ]
}`},
	})
	require.NoError(t, err)
	require.Len(t, result.RuntimeConfig.ConfigEntryBootstrap, 1)

	var p256Warnings []string
	for _, w := range result.Warnings {
		if strings.Contains(w, `does not include "P-256"`) {
			p256Warnings = append(p256Warnings, w)
		}
	}
	require.Len(t, p256Warnings, 2)
	require.Contains(t, p256Warnings[0], "config_entries.bootstrap[0]: mesh TLS.Incoming.ECDHCurves")
	require.Contains(t, p256Warnings[1], "config_entries.bootstrap[0]: mesh TLS.Outgoing.ECDHCurves")
}
