package oci

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/core"
	"golang.org/x/crypto/ssh"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
)

type fakeServiceError struct {
	statusCode   int
	code         string
	message      string
	opcRequestID string
}

func (f fakeServiceError) Error() string {
	return fmt.Sprintf("HTTP %d %s: %s", f.statusCode, f.code, f.message)
}

func (f fakeServiceError) GetHTTPStatusCode() int   { return f.statusCode }
func (f fakeServiceError) GetCode() string          { return f.code }
func (f fakeServiceError) GetMessage() string       { return f.message }
func (f fakeServiceError) GetOpcRequestID() string  { return f.opcRequestID }

var _ common.ServiceError = fakeServiceError{}

type fakeTimeoutNetError struct{}

func (fakeTimeoutNetError) Error() string   { return "i/o timeout" }
func (fakeTimeoutNetError) Timeout() bool   { return true }
func (fakeTimeoutNetError) Temporary() bool { return true }

var _ net.Error = fakeTimeoutNetError{}

func TestParseRawConfig_Valid(t *testing.T) {
	raw := `
[DEFAULT]
user=ocid1.user.oc1..aaaaaaaexampleuser
fingerprint=12:34:56:78:90:ab:cd:ef:12:34:56:78:90:ab:cd:ef
tenancy=ocid1.tenancy.oc1..aaaaaaaexampletenancy
region=ap-tokyo-1
key_file=~/.oci/oci_api_key.pem
`
	parsed, err := ParseRawConfig(raw)
	if err != nil {
		t.Fatalf("ParseRawConfig returned unexpected error: %v", err)
	}
	if parsed.UserOCID != "ocid1.user.oc1..aaaaaaaexampleuser" {
		t.Errorf("unexpected UserOCID: %q", parsed.UserOCID)
	}
	if parsed.Fingerprint != "12:34:56:78:90:ab:cd:ef:12:34:56:78:90:ab:cd:ef" {
		t.Errorf("unexpected Fingerprint: %q", parsed.Fingerprint)
	}
	if parsed.TenancyOCID != "ocid1.tenancy.oc1..aaaaaaaexampletenancy" {
		t.Errorf("unexpected TenancyOCID: %q", parsed.TenancyOCID)
	}
	if parsed.Region != "ap-tokyo-1" {
		t.Errorf("unexpected Region: %q", parsed.Region)
	}
}

func TestParseRawConfig_CommentsAndWhitespaceAndMultipleProfiles(t *testing.T) {
	raw := `
# Leading comment
; Semicolon comment

[SECONDARY]
user = ocid1.user.oc1..secondary
fingerprint = aa:bb
tenancy = ocid1.tenancy.oc1..secondary
region = us-ashburn-1

[DEFAULT]
  # Comment inside section
  ; Another comment
  user = ocid1.user.oc1..defaultuser
  fingerprint = 00:11:22:33
  tenancy = ocid1.tenancy.oc1..defaulttenancy
  region = ap-singapore-1
`
	parsed, err := ParseRawConfig(raw)
	if err != nil {
		t.Fatalf("ParseRawConfig returned unexpected error: %v", err)
	}
	if parsed.UserOCID != "ocid1.user.oc1..defaultuser" {
		t.Errorf("expected DEFAULT profile user, got %q", parsed.UserOCID)
	}
	if parsed.Region != "ap-singapore-1" {
		t.Errorf("expected DEFAULT profile region, got %q", parsed.Region)
	}
}

func TestParseRawConfig_FirstProfileFallback(t *testing.T) {
	raw := `
[CUSTOM]
user=ocid1.user.oc1..custom
fingerprint=aa:bb:cc
tenancy=ocid1.tenancy.oc1..custom
region=eu-frankfurt-1
`
	parsed, err := ParseRawConfig(raw)
	if err != nil {
		t.Fatalf("ParseRawConfig returned unexpected error: %v", err)
	}
	if parsed.UserOCID != "ocid1.user.oc1..custom" || parsed.Region != "eu-frankfurt-1" {
		t.Errorf("unexpected parsed config: %+v", parsed)
	}
}

func TestParseRawConfig_MissingFields(t *testing.T) {
	raw := `
[DEFAULT]
user=ocid1.user.oc1..onlyuser
region=us-phoenix-1
`
	_, err := ParseRawConfig(raw)
	if err == nil {
		t.Fatal("expected error for missing fingerprint and tenancy, got nil")
	}
	if !strings.Contains(err.Error(), "fingerprint") || !strings.Contains(err.Error(), "tenancy") {
		t.Errorf("expected error to mention missing fields, got: %v", err)
	}
}

func TestParseRawConfig_Empty(t *testing.T) {
	_, err := ParseRawConfig("   \n# only comments\n; more comments\n")
	if err == nil {
		t.Fatal("expected error for empty config, got nil")
	}
}

func TestGenerateEd25519KeyPair(t *testing.T) {
	pair, err := GenerateEd25519KeyPair()
	if err != nil {
		t.Fatalf("GenerateEd25519KeyPair failed: %v", err)
	}
	if !strings.HasPrefix(pair.PublicKey, "ssh-ed25519 ") {
		t.Fatalf("expected ssh-ed25519 public key prefix, got %q", pair.PublicKey)
	}
	if !strings.Contains(pair.PrivateKeyPEM, "BEGIN OPENSSH PRIVATE KEY") {
		t.Fatalf("expected OPENSSH PRIVATE KEY PEM header, got %q", pair.PrivateKeyPEM)
	}

	// Verify public key parses cleanly.
	pubKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pair.PublicKey))
	if err != nil {
		t.Fatalf("ssh.ParseAuthorizedKey failed: %v", err)
	}

	// Verify private key PEM parses back via ssh.ParseRawPrivateKey and matches public key.
	rawPriv, err := ssh.ParseRawPrivateKey([]byte(pair.PrivateKeyPEM))
	if err != nil {
		t.Fatalf("ssh.ParseRawPrivateKey failed: %v", err)
	}
	privPtr, ok := rawPriv.(*ed25519.PrivateKey)
	if !ok {
		t.Fatalf("expected *ed25519.PrivateKey, got %T", rawPriv)
	}
	derivedPub, err := ssh.NewPublicKey(privPtr.Public())
	if err != nil {
		t.Fatalf("ssh.NewPublicKey failed: %v", err)
	}
	if string(derivedPub.Marshal()) != string(pubKey.Marshal()) {
		t.Fatal("derived public key does not match generated public key")
	}
}

func TestClassifyLaunchError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantKind LaunchErrorKind
		wantCode string
		wantHTTP int
	}{
		{
			name: "capacity 500 InternalError",
			err: fakeServiceError{
				statusCode:   500,
				code:         "InternalError",
				message:      "Out of host capacity.",
				opcRequestID: "req-cap-1",
			},
			wantKind: ErrKindCapacity,
			wantCode: "InternalError",
			wantHTTP: 500,
		},
		{
			name: "capacity for shape message",
			err: fakeServiceError{
				statusCode: 500,
				code:       "InternalError",
				message:    "Out of capacity for shape VM.Standard.A1.Flex in availability domain AD-1",
			},
			wantKind: ErrKindCapacity,
			wantCode: "InternalError",
			wantHTTP: 500,
		},
		{
			name: "429 rate limit",
			err: fakeServiceError{
				statusCode:   429,
				code:         "TooManyRequests",
				message:      "Too many requests for the user",
				opcRequestID: "req-429-1",
			},
			wantKind: ErrKindRateLimit,
			wantCode: "TooManyRequests",
			wantHTTP: 429,
		},
		{
			name: "LimitExceeded 400 fatal",
			err: fakeServiceError{
				statusCode:   400,
				code:         "LimitExceeded",
				message:      "The following service limits were exceeded: standard-a1-core-count",
				opcRequestID: "req-lim-1",
			},
			wantKind: ErrKindFatal,
			wantCode: "LimitExceeded",
			wantHTTP: 400,
		},
		{
			name: "404 NotAuthorizedOrNotFound fatal",
			err: fakeServiceError{
				statusCode: 404,
				code:       "NotAuthorizedOrNotFound",
				message:    "Authorization failed or requested resource not found",
			},
			wantKind: ErrKindFatal,
			wantCode: "NotAuthorizedOrNotFound",
			wantHTTP: 404,
		},
		{
			name: "503 ServiceUnavailable network",
			err: fakeServiceError{
				statusCode: 503,
				code:       "ServiceUnavailable",
				message:    "Service temporarily unavailable",
			},
			wantKind: ErrKindNetwork,
			wantCode: "ServiceUnavailable",
			wantHTTP: 503,
		},
		{
			name: "generic 500 InternalError network",
			err: fakeServiceError{
				statusCode: 500,
				code:       "InternalError",
				message:    "An internal server error occurred",
			},
			wantKind: ErrKindNetwork,
			wantCode: "InternalError",
			wantHTTP: 500,
		},
		{
			name:     "net.Error timeout network",
			err:      fakeTimeoutNetError{},
			wantKind: ErrKindNetwork,
		},
		{
			name:     "context.DeadlineExceeded network",
			err:      context.DeadlineExceeded,
			wantKind: ErrKindNetwork,
		},
		{
			name:     "io.EOF network",
			err:      io.EOF,
			wantKind: ErrKindNetwork,
		},
		{
			name:     "context.Canceled fatal",
			err:      context.Canceled,
			wantKind: ErrKindFatal,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyLaunchError(tc.err)
			if got == nil {
				t.Fatal("expected non-nil *LaunchError")
			}
			if got.Kind != tc.wantKind {
				t.Errorf("Kind = %q, want %q (err: %v)", got.Kind, tc.wantKind, got)
			}
			if tc.wantCode != "" && got.Code != tc.wantCode {
				t.Errorf("Code = %q, want %q", got.Code, tc.wantCode)
			}
			if tc.wantHTTP != 0 && got.StatusCode != tc.wantHTTP {
				t.Errorf("StatusCode = %d, want %d", got.StatusCode, tc.wantHTTP)
			}
			if !errors.Is(got, tc.err) {
				t.Errorf("errors.Is(got, tc.err) = false; Unwrap did not preserve original error")
			}
			if got.Error() == "" {
				t.Error("expected non-empty Error() string")
			}
			// Idempotence check: classifying an already classified LaunchError returns it unchanged.
			if again := ClassifyLaunchError(got); again != got {
				t.Error("ClassifyLaunchError should be idempotent for *LaunchError")
			}
		})
	}

	if ClassifyLaunchError(nil) != nil {
		t.Error("ClassifyLaunchError(nil) should return nil")
	}
}

func TestBuildLaunchInstanceRequest_FlexAndFixedShapes(t *testing.T) {
	flexPreset := config.Preset{
		DisplayName:         "arm-box",
		Shape:               "VM.Standard.A1.Flex",
		OCPUs:               4,
		MemoryInGBs:         24,
		BootVolumeSizeInGBs: 100,
		SubnetID:            "ocid1.subnet.oc1..test",
		ImageID:             "ocid1.image.oc1..test",
		AssignPublicIP:      true,
		FaultDomain:         "FAULT-DOMAIN-2",
		SSHPublicKey:        "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITestKey user@host",
	}

	flexReq := buildLaunchInstanceRequest("ocid1.compartment.oc1..test", flexPreset, "Uocm:AP-TOKYO-1-AD-1")
	if flexReq.RequestMetadata.RetryPolicy == nil {
		t.Fatal("expected explicit NoRetryPolicy on LaunchInstanceRequest")
	}
	if flexReq.RequestMetadata.RetryPolicy.MaximumNumberAttempts != 1 {
		t.Errorf("expected MaximumNumberAttempts=1 (NoRetryPolicy), got %d", flexReq.RequestMetadata.RetryPolicy.MaximumNumberAttempts)
	}
	if flexReq.ShapeConfig == nil {
		t.Fatal("expected ShapeConfig for Flex shape")
	}
	if *flexReq.ShapeConfig.Ocpus != 4 || *flexReq.ShapeConfig.MemoryInGBs != 24 {
		t.Errorf("unexpected ShapeConfig: ocpus=%v mem=%v", *flexReq.ShapeConfig.Ocpus, *flexReq.ShapeConfig.MemoryInGBs)
	}
	if flexReq.FaultDomain == nil || *flexReq.FaultDomain != "FAULT-DOMAIN-2" {
		t.Errorf("unexpected FaultDomain: %v", flexReq.FaultDomain)
	}
	src, ok := flexReq.SourceDetails.(core.InstanceSourceViaImageDetails)
	if !ok || src.BootVolumeSizeInGBs == nil || *src.BootVolumeSizeInGBs != 100 {
		t.Errorf("unexpected SourceDetails: %#v", flexReq.SourceDetails)
	}
	if flexReq.Metadata["ssh_authorized_keys"] != flexPreset.SSHPublicKey {
		t.Errorf("unexpected ssh_authorized_keys metadata: %q", flexReq.Metadata["ssh_authorized_keys"])
	}

	fixedPreset := config.Preset{
		DisplayName:    "micro-box",
		Shape:          "VM.Standard.E2.1.Micro",
		OCPUs:          1,
		MemoryInGBs:    1,
		SubnetID:       "ocid1.subnet.oc1..test",
		ImageID:        "ocid1.image.oc1..test",
		AssignPublicIP: true,
	}
	fixedReq := buildLaunchInstanceRequest("ocid1.compartment.oc1..test", fixedPreset, "Uocm:AP-TOKYO-1-AD-1")
	if fixedReq.ShapeConfig != nil {
		t.Errorf("expected nil ShapeConfig for fixed shape VM.Standard.E2.1.Micro, got %+v", fixedReq.ShapeConfig)
	}
	if fixedReq.FaultDomain != nil {
		t.Errorf("expected nil FaultDomain when unset, got %q", *fixedReq.FaultDomain)
	}
}

func TestSortSubnets_PublicFirst(t *testing.T) {
	subnets := []SubnetItem{
		{ID: "priv-1", DisplayName: "alpha-private", ProhibitPublicIP: true},
		{ID: "pub-2", DisplayName: "zeta-public", ProhibitPublicIP: false},
		{ID: "pub-1", DisplayName: "alpha-public", ProhibitPublicIP: false},
	}
	sortSubnets(subnets)

	if subnets[0].ID != "pub-1" || subnets[1].ID != "pub-2" || subnets[2].ID != "priv-1" {
		t.Fatalf("unexpected subnet sort order: %+v", subnets)
	}
}
