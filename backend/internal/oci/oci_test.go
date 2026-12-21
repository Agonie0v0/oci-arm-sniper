package oci

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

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

func TestBuildLaunchInstanceRequest_FullOptions(t *testing.T) {
	cloudInit := "#!/bin/bash\nset -euo pipefail\necho 'hello oci'\n"
	preset := config.Preset{
		DisplayName:                    "arm-full-opts",
		Shape:                          "VM.Standard.A1.Flex",
		OCPUs:                          4,
		MemoryInGBs:                    24,
		BootVolumeSizeInGBs:            100,
		BootVolumeVpusPerGB:            20,
		SubnetID:                       "ocid1.subnet.oc1..full",
		ImageID:                        "ocid1.image.oc1..full",
		AssignPublicIP:                 true,
		AssignIPv6IP:                   true,
		PrivateIP:                      " 10.0.0.42 ",
		HostnameLabel:                  " arm-node-01 ",
		NsgIDs:                         []string{" ocid1.networksecuritygroup.oc1..a ", "  ", "", "ocid1.networksecuritygroup.oc1..b"},
		IsPvEncryptionInTransitEnabled: true,
		DisableLegacyIMDS:              true,
		SSHPublicKey:                   "  ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITestKey user@host  ",
		CloudInitScript:                cloudInit,
	}

	req := buildLaunchInstanceRequest("ocid1.compartment.oc1..test", preset, "Uocm:AP-TOKYO-1-AD-1")

	// VNIC options
	vnic := req.CreateVnicDetails
	if vnic == nil {
		t.Fatal("expected non-nil CreateVnicDetails")
	}
	if vnic.AssignIpv6Ip == nil || !*vnic.AssignIpv6Ip {
		t.Errorf("expected AssignIpv6Ip=true, got %v", vnic.AssignIpv6Ip)
	}
	if vnic.PrivateIp == nil || *vnic.PrivateIp != "10.0.0.42" {
		t.Errorf("expected trimmed PrivateIp=10.0.0.42, got %v", vnic.PrivateIp)
	}
	if vnic.HostnameLabel == nil || *vnic.HostnameLabel != "arm-node-01" {
		t.Errorf("expected trimmed HostnameLabel=arm-node-01, got %v", vnic.HostnameLabel)
	}
	if vnic.AssignPrivateDnsRecord == nil || !*vnic.AssignPrivateDnsRecord {
		t.Errorf("expected AssignPrivateDnsRecord=true when HostnameLabel is set, got %v", vnic.AssignPrivateDnsRecord)
	}
	wantNSGs := []string{"ocid1.networksecuritygroup.oc1..a", "ocid1.networksecuritygroup.oc1..b"}
	if len(vnic.NsgIds) != len(wantNSGs) || vnic.NsgIds[0] != wantNSGs[0] || vnic.NsgIds[1] != wantNSGs[1] {
		t.Errorf("NsgIds = %#v, want %#v", vnic.NsgIds, wantNSGs)
	}

	// Boot volume VPU/GB
	src, ok := req.SourceDetails.(core.InstanceSourceViaImageDetails)
	if !ok {
		t.Fatalf("expected InstanceSourceViaImageDetails, got %T", req.SourceDetails)
	}
	if src.BootVolumeSizeInGBs == nil || *src.BootVolumeSizeInGBs != 100 {
		t.Errorf("BootVolumeSizeInGBs = %v, want 100", src.BootVolumeSizeInGBs)
	}
	if src.BootVolumeVpusPerGB == nil || *src.BootVolumeVpusPerGB != 20 {
		t.Errorf("BootVolumeVpusPerGB = %v, want 20", src.BootVolumeVpusPerGB)
	}

	// Security & IMDS options
	if req.IsPvEncryptionInTransitEnabled == nil || !*req.IsPvEncryptionInTransitEnabled {
		t.Errorf("expected IsPvEncryptionInTransitEnabled=true, got %v", req.IsPvEncryptionInTransitEnabled)
	}
	if req.InstanceOptions == nil || req.InstanceOptions.AreLegacyImdsEndpointsDisabled == nil || !*req.InstanceOptions.AreLegacyImdsEndpointsDisabled {
		t.Errorf("expected InstanceOptions.AreLegacyImdsEndpointsDisabled=true, got %+v", req.InstanceOptions)
	}

	// Metadata (SSH + Cloud-Init Base64 user_data)
	if req.Metadata["ssh_authorized_keys"] != "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITestKey user@host" {
		t.Errorf("unexpected ssh_authorized_keys: %q", req.Metadata["ssh_authorized_keys"])
	}
	rawUserData, ok := req.Metadata["user_data"]
	if !ok || rawUserData == "" {
		t.Fatalf("expected non-empty user_data in Metadata, got %#v", req.Metadata)
	}
	decoded, err := base64.StdEncoding.DecodeString(rawUserData)
	if err != nil {
		t.Fatalf("user_data is not valid base64: %v", err)
	}
	if string(decoded) != cloudInit {
		t.Errorf("decoded user_data = %q, want %q", string(decoded), cloudInit)
	}

	// Verify optional fields stay nil/omitted when unset or below threshold (e.g. VPU < 10)
	minimalReq := buildLaunchInstanceRequest("ocid1.compartment.oc1..test", config.Preset{
		DisplayName:         "minimal",
		Shape:               "VM.Standard.A1.Flex",
		OCPUs:               1,
		MemoryInGBs:         6,
		BootVolumeVpusPerGB: 5,
		SubnetID:            "ocid1.subnet.oc1..min",
		ImageID:             "ocid1.image.oc1..min",
		NsgIDs:              []string{"", "   "},
		CloudInitScript:     "   \n\t  ",
	}, "Uocm:AP-TOKYO-1-AD-1")

	minSrc := minimalReq.SourceDetails.(core.InstanceSourceViaImageDetails)
	if minSrc.BootVolumeVpusPerGB != nil {
		t.Errorf("expected nil BootVolumeVpusPerGB for value < 10, got %d", *minSrc.BootVolumeVpusPerGB)
	}
	if minimalReq.CreateVnicDetails.AssignIpv6Ip != nil {
		t.Errorf("expected nil AssignIpv6Ip when disabled")
	}
	if minimalReq.CreateVnicDetails.PrivateIp != nil {
		t.Errorf("expected nil PrivateIp when empty")
	}
	if minimalReq.CreateVnicDetails.HostnameLabel != nil {
		t.Errorf("expected nil HostnameLabel when empty")
	}
	if minimalReq.CreateVnicDetails.AssignPrivateDnsRecord != nil {
		t.Errorf("expected nil AssignPrivateDnsRecord when unset")
	}
	if len(minimalReq.CreateVnicDetails.NsgIds) != 0 {
		t.Errorf("expected empty NsgIds when only whitespace entries provided, got %#v", minimalReq.CreateVnicDetails.NsgIds)
	}
	if minimalReq.IsPvEncryptionInTransitEnabled != nil {
		t.Errorf("expected nil IsPvEncryptionInTransitEnabled when disabled")
	}
	if minimalReq.InstanceOptions != nil {
		t.Errorf("expected nil InstanceOptions when DisableLegacyIMDS is false")
	}
	if len(minimalReq.Metadata) != 0 {
		t.Errorf("expected empty Metadata when SSH & CloudInitScript are blank, got %#v", minimalReq.Metadata)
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

func TestClassifyLaunchError_RateGuardError(t *testing.T) {
	tests := []struct {
		name           string
		err            error
		wantKind       LaunchErrorKind
		wantRetryAfter time.Duration
	}{
		{
			name: "rate guard global 429",
			err: &RateGuardError{
				Reason:     "OCI 全局 429 冷却中，请等待 5 分钟",
				RetryAfter: 5 * time.Minute,
				Is429:      true,
			},
			wantKind:       ErrKindRateLimit,
			wantRetryAfter: 5 * time.Minute,
		},
		{
			name: "rate guard hourly budget",
			err: &RateGuardError{
				Reason:     "已达到每小时 OCI API 总请求上限 (60/60)，请等待 10 分钟",
				RetryAfter: 10 * time.Minute,
				IsBudget:   true,
			},
			wantKind:       ErrKindBudget,
			wantRetryAfter: 10 * time.Minute,
		},
		{
			name: "wrapped rate guard cooldown",
			err: fmt.Errorf("preflight: %w", &RateGuardError{
				Reason:     "操作过于频繁，请 20 秒后再试",
				RetryAfter: 20 * time.Second,
				IsCooldown: true,
			}),
			wantKind:       ErrKindFatal,
			wantRetryAfter: 20 * time.Second,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyLaunchError(tc.err)
			if got == nil {
				t.Fatal("expected non-nil *LaunchError")
			}
			if got.Kind != tc.wantKind {
				t.Errorf("Kind = %q, want %q", got.Kind, tc.wantKind)
			}
			if got.RetryAfter != tc.wantRetryAfter {
				t.Errorf("RetryAfter = %v, want %v", got.RetryAfter, tc.wantRetryAfter)
			}
			if !errors.Is(got, tc.err) {
				t.Error("expected Unwrap to preserve original error")
			}
		})
	}
}

func TestBuildSDKClients_ConfiguresNoRetryPolicy(t *testing.T) {
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate test RSA key: %v", err)
	}
	keyPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privKey),
	}))

	cfg := config.OCIConfig{
		TenancyOCID: "ocid1.tenancy.oc1..test",
		UserOCID:    "ocid1.user.oc1..test",
		Fingerprint: "12:34:56:78:90:ab:cd:ef:12:34:56:78:90:ab:cd:ef",
		Region:      "ap-tokyo-1",
	}

	computeClient, networkClient, identityClient, err := buildSDKClients(cfg, "ap-tokyo-1", keyPEM)
	if err != nil {
		t.Fatalf("buildSDKClients failed: %v", err)
	}

	checkNoRetry := func(name string, policy *common.RetryPolicy) {
		t.Helper()
		if policy == nil {
			t.Fatalf("%s: expected non-nil RetryPolicy (NoRetryPolicy)", name)
		}
		if policy.MaximumNumberAttempts != 1 {
			t.Errorf("%s: MaximumNumberAttempts = %d, want 1 (NoRetryPolicy)", name, policy.MaximumNumberAttempts)
		}
	}

	checkNoRetry("computeClient", computeClient.RetryPolicy())
	checkNoRetry("networkClient", networkClient.RetryPolicy())
	checkNoRetry("identityClient", identityClient.RetryPolicy())
}

func TestBuildSDKClients_IgnoresEnvProxy(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("ALL_PROXY", "socks5://127.0.0.1:1")

	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate test RSA key: %v", err)
	}
	keyPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privKey),
	}))

	cfg := config.OCIConfig{
		TenancyOCID: "ocid1.tenancy.oc1..test",
		UserOCID:    "ocid1.user.oc1..test",
		Fingerprint: "12:34:56:78:90:ab:cd:ef:12:34:56:78:90:ab:cd:ef",
		Region:      "ap-tokyo-1",
	}

	computeClient, networkClient, identityClient, err := buildSDKClients(cfg, "ap-tokyo-1", keyPEM)
	if err != nil {
		t.Fatalf("buildSDKClients failed: %v", err)
	}

	assertDirectClient := func(name string, dispatcher common.HTTPRequestDispatcher) {
		t.Helper()
		hc, ok := dispatcher.(*http.Client)
		if !ok || hc == nil {
			t.Fatalf("%s: expected *http.Client, got %T", name, dispatcher)
		}
		tr, ok := hc.Transport.(*http.Transport)
		if !ok || tr == nil {
			t.Fatalf("%s: expected *http.Transport, got %T", name, hc.Transport)
		}
		if tr.Proxy != nil {
			t.Fatalf("%s: expected Transport.Proxy == nil to strictly bypass all proxies", name)
		}
	}

	assertDirectClient("computeClient", computeClient.HTTPClient)
	assertDirectClient("networkClient", networkClient.HTTPClient)
	assertDirectClient("identityClient", identityClient.HTTPClient)
}

func TestOCIClient_DiscoverCacheAndObserve429(t *testing.T) {
	guard := NewRateGuard(func() config.RateLimitConfig {
		return config.RateLimitConfig{
			MaxRequestsPerHour:   60,
			MinRequestGapMs:      0,
			DiscoverCacheSec:     300,
			ActionCooldownSec:    30,
			ProbeCooldownSec:     60,
			Global429CooldownSec: 600,
		}
	})

	client := &ociClient{
		cfg: config.OCIConfig{
			TenancyOCID: "ocid1.tenancy.oc1..test",
			Region:      "ap-tokyo-1",
		},
		region: "ap-tokyo-1",
		guard:  guard,
	}

	// Pre-populate discover cache and verify Discover / DiscoverWithOptions(..., false) returns it without OCI SDK calls.
	cacheKey := "ap-tokyo-1|VM.Standard.A1.Flex|ocid1.tenancy.oc1..test"
	guard.SetDiscoverCache(cacheKey, &DiscoverResult{
		Region:              "ap-tokyo-1",
		AvailabilityDomains: []string{"Uocm:AP-TOKYO-1-AD-1"},
	})

	res, err := client.Discover(context.Background(), "", "VM.Standard.A1.Flex", "")
	if err != nil {
		t.Fatalf("Discover cache hit returned error: %v", err)
	}
	if !res.FromCache || res.CachedUntil == nil {
		t.Fatalf("expected FromCache=true and non-nil CachedUntil, got %+v", res)
	}
	if len(res.AvailabilityDomains) != 1 || res.AvailabilityDomains[0] != "Uocm:AP-TOKYO-1-AD-1" {
		t.Errorf("unexpected cached ADs: %+v", res.AvailabilityDomains)
	}

	// Verify observeErr triggers global 429 on OCI 429 ServiceError.
	client.observeErr(fakeServiceError{
		statusCode: 429,
		code:       "TooManyRequests",
		message:    "Too many requests",
	})
	if guard.Status().Global429Until == nil {
		t.Fatal("expected observeErr(429) to activate Global429Until")
	}

	// Subsequent LaunchInstance must be immediately blocked by RateGuard as ErrKindRateLimit.
	_, launchErr := client.LaunchInstance(context.Background(), config.Preset{Region: "ap-tokyo-1"}, "AD-1")
	classified := ClassifyLaunchError(launchErr)
	if classified == nil || classified.Kind != ErrKindRateLimit || classified.RetryAfter <= 0 {
		t.Fatalf("expected ErrKindRateLimit with positive RetryAfter, got %+v", classified)
	}
}

func TestBuildUpdateInstanceRequest(t *testing.T) {
	req := buildUpdateInstanceRequest(config.Preset{
		Mode:             config.PresetModeUpgrade,
		TargetInstanceID: "ocid1.instance.oc1.ap-tokyo-1.demo",
		Shape:            "VM.Standard.A1.Flex",
		OCPUs:            4,
		MemoryInGBs:      24,
		SSHPublicKey:     "ssh-ed25519 AAAA...should-not-be-sent",
		CloudInitScript:  "#!/bin/bash\necho no",
	})

	if req.InstanceId == nil || *req.InstanceId != "ocid1.instance.oc1.ap-tokyo-1.demo" {
		t.Fatalf("unexpected InstanceId: %v", req.InstanceId)
	}
	if req.RequestMetadata.RetryPolicy == nil {
		t.Fatal("expected NoRetryPolicy on UpdateInstanceRequest")
	}
	if req.UpdateInstanceDetails.Shape == nil || *req.UpdateInstanceDetails.Shape != "VM.Standard.A1.Flex" {
		t.Fatalf("unexpected Shape: %v", req.UpdateInstanceDetails.Shape)
	}
	if req.UpdateInstanceDetails.ShapeConfig == nil ||
		req.UpdateInstanceDetails.ShapeConfig.Ocpus == nil || *req.UpdateInstanceDetails.ShapeConfig.Ocpus != 4 ||
		req.UpdateInstanceDetails.ShapeConfig.MemoryInGBs == nil || *req.UpdateInstanceDetails.ShapeConfig.MemoryInGBs != 24 {
		t.Fatalf("unexpected ShapeConfig: %+v", req.UpdateInstanceDetails.ShapeConfig)
	}
	if len(req.UpdateInstanceDetails.Metadata) != 0 {
		t.Fatalf("UpdateInstance must not overwrite instance metadata, got %+v", req.UpdateInstanceDetails.Metadata)
	}
}
