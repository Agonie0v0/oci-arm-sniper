package oci

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/core"
	"github.com/oracle/oci-go-sdk/v65/identity"
	"golang.org/x/crypto/ssh"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
)

const (
	defaultMaxDiscoveredImages = 50
	waitInstancePollInterval   = 5 * time.Second
)

// SubnetItem represents a discovered OCI subnet.
type SubnetItem struct {
	ID               string `json:"id"`
	DisplayName      string `json:"display_name"`
	CIDRBlock        string `json:"cidr_block"`
	VcnID            string `json:"vcn_id"`
	ProhibitPublicIP bool   `json:"prohibit_public_ip"`
}

// ImageItem represents a discovered OCI compute image.
type ImageItem struct {
	ID                     string `json:"id"`
	DisplayName            string `json:"display_name"`
	OperatingSystem        string `json:"operating_system"`
	OperatingSystemVersion string `json:"operating_system_version"`
	TimeCreated            string `json:"time_created"`
}

// InstanceSummary summarizes an OCI compute instance and its primary IP addresses.
type InstanceSummary struct {
	ID                 string `json:"id"`
	DisplayName        string `json:"display_name"`
	LifecycleState     string `json:"lifecycle_state"`
	Shape              string `json:"shape"`
	AvailabilityDomain string `json:"availability_domain"`
	PublicIP           string `json:"public_ip"`
	PrivateIP          string `json:"private_ip"`
}

// TestConnectionResult holds the outcome of an OCI connectivity check.
type TestConnectionResult struct {
	TenancyName string            `json:"tenancy_name"`
	Region      string            `json:"region"`
	Instances   []InstanceSummary `json:"instances"`
}

// DiscoverResult holds discovered OCI resources for a region and compartment.
type DiscoverResult struct {
	Region              string            `json:"region"`
	AvailabilityDomains []string          `json:"availability_domains"`
	FaultDomains        []string          `json:"fault_domains"`
	Subnets             []SubnetItem      `json:"subnets"`
	Images              []ImageItem       `json:"images"`
	Instances           []InstanceSummary `json:"instances"`
}

// PreflightCheck represents a single preflight validation step.
type PreflightCheck struct {
	Name    string `json:"name"`
	Passed  bool   `json:"passed"`
	Message string `json:"message"`
}

// PreflightResult aggregates all preflight validation results.
type PreflightResult struct {
	Passed bool             `json:"passed"`
	Checks []PreflightCheck `json:"checks"`
}

// LaunchErrorKind classifies OCI LaunchInstance errors for retry policy decisions.
type LaunchErrorKind string

const (
	ErrKindCapacity  LaunchErrorKind = "capacity"
	ErrKindRateLimit LaunchErrorKind = "rate_limit"
	ErrKindNetwork   LaunchErrorKind = "network"
	ErrKindFatal     LaunchErrorKind = "fatal"
)

// LaunchError wraps an error returned during LaunchInstance with structured OCI diagnostics.
type LaunchError struct {
	Kind         LaunchErrorKind
	StatusCode   int
	Code         string
	Message      string
	OpcRequestID string
	Err          error
}

// Error implements the error interface.
func (e *LaunchError) Error() string {
	if e == nil {
		return ""
	}
	var parts []string
	parts = append(parts, fmt.Sprintf("[%s]", e.Kind))
	if e.StatusCode > 0 {
		parts = append(parts, fmt.Sprintf("HTTP %d", e.StatusCode))
	}
	if e.Code != "" {
		parts = append(parts, e.Code)
	}
	if e.Message != "" {
		parts = append(parts, e.Message)
	} else if e.Err != nil {
		parts = append(parts, e.Err.Error())
	}
	if e.OpcRequestID != "" {
		parts = append(parts, fmt.Sprintf("(opc-request-id: %s)", e.OpcRequestID))
	}
	return strings.Join(parts, " ")
}

// Unwrap returns the underlying error.
func (e *LaunchError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// Client defines the OCI API operations required by the sniping engine and HTTP handlers.
type Client interface {
	FindAliveInstance(ctx context.Context, compartmentID, displayName string) (*InstanceSummary, error)
	LaunchInstance(ctx context.Context, preset config.Preset, ad string) (*config.SniperResult, error)
	WaitForInstanceIP(ctx context.Context, instanceID string, timeout time.Duration) (lifecycleState, publicIP, privateIP string, err error)
	Preflight(ctx context.Context, preset config.Preset) (*PreflightResult, error)
	TestConnection(ctx context.Context) (*TestConnectionResult, error)
	Discover(ctx context.Context, region, shape, compartmentID string) (*DiscoverResult, error)
}

type ociClient struct {
	cfg      config.OCIConfig
	region   string
	keyPEM   string
	compute  core.ComputeClient
	network  core.VirtualNetworkClient
	identity identity.IdentityClient
}

// NewClient constructs a live OCI Client from OCIConfig and an optional region override.
func NewClient(cfg config.OCIConfig, regionOverride string) (Client, error) {
	region := strings.TrimSpace(regionOverride)
	if region == "" {
		region = strings.TrimSpace(cfg.Region)
	}
	if strings.TrimSpace(cfg.TenancyOCID) == "" {
		return nil, fmt.Errorf("oci tenancy_ocid is required")
	}
	if strings.TrimSpace(cfg.UserOCID) == "" {
		return nil, fmt.Errorf("oci user_ocid is required")
	}
	if strings.TrimSpace(cfg.Fingerprint) == "" {
		return nil, fmt.Errorf("oci fingerprint is required")
	}
	if region == "" {
		return nil, fmt.Errorf("oci region is required")
	}
	if strings.TrimSpace(cfg.KeyFilePath) == "" {
		return nil, fmt.Errorf("oci key_file_path is required")
	}

	keyBytes, err := os.ReadFile(cfg.KeyFilePath)
	if err != nil {
		return nil, fmt.Errorf("read OCI private key %q: %w", cfg.KeyFilePath, err)
	}
	keyPEM := string(keyBytes)

	computeClient, networkClient, identityClient, err := buildSDKClients(cfg, region, keyPEM)
	if err != nil {
		return nil, err
	}

	return &ociClient{
		cfg:      cfg,
		region:   region,
		keyPEM:   keyPEM,
		compute:  computeClient,
		network:  networkClient,
		identity: identityClient,
	}, nil
}

func buildSDKClients(cfg config.OCIConfig, region, keyPEM string) (core.ComputeClient, core.VirtualNetworkClient, identity.IdentityClient, error) {
	var passphrasePtr *string
	if cfg.Passphrase != "" {
		p := cfg.Passphrase
		passphrasePtr = &p
	}

	provider := common.NewRawConfigurationProvider(
		strings.TrimSpace(cfg.TenancyOCID),
		strings.TrimSpace(cfg.UserOCID),
		strings.TrimSpace(region),
		strings.TrimSpace(cfg.Fingerprint),
		keyPEM,
		passphrasePtr,
	)

	computeClient, err := core.NewComputeClientWithConfigurationProvider(provider)
	if err != nil {
		return core.ComputeClient{}, core.VirtualNetworkClient{}, identity.IdentityClient{}, fmt.Errorf("create OCI compute client: %w", err)
	}
	networkClient, err := core.NewVirtualNetworkClientWithConfigurationProvider(provider)
	if err != nil {
		return core.ComputeClient{}, core.VirtualNetworkClient{}, identity.IdentityClient{}, fmt.Errorf("create OCI virtual network client: %w", err)
	}
	identityClient, err := identity.NewIdentityClientWithConfigurationProvider(provider)
	if err != nil {
		return core.ComputeClient{}, core.VirtualNetworkClient{}, identity.IdentityClient{}, fmt.Errorf("create OCI identity client: %w", err)
	}

	return computeClient, networkClient, identityClient, nil
}

func (c *ociClient) clientsForRegion(region string) (string, core.ComputeClient, core.VirtualNetworkClient, identity.IdentityClient, error) {
	effective := strings.TrimSpace(region)
	if effective == "" || effective == c.region {
		return c.region, c.compute, c.network, c.identity, nil
	}
	computeClient, networkClient, identityClient, err := buildSDKClients(c.cfg, effective, c.keyPEM)
	if err != nil {
		return "", core.ComputeClient{}, core.VirtualNetworkClient{}, identity.IdentityClient{}, err
	}
	return effective, computeClient, networkClient, identityClient, nil
}

// ClassifyLaunchError classifies an error from LaunchInstance into capacity, rate_limit, network, or fatal.
func ClassifyLaunchError(err error) *LaunchError {
	if err == nil {
		return nil
	}
	var existing *LaunchError
	if errors.As(err, &existing) {
		return existing
	}

	if svcErr, ok := common.IsServiceError(err); ok {
		status := svcErr.GetHTTPStatusCode()
		code := svcErr.GetCode()
		msg := svcErr.GetMessage()
		opcReqID := svcErr.GetOpcRequestID()
		msgLower := strings.ToLower(msg)

		kind := ErrKindFatal
		switch {
		case status == 429 || strings.EqualFold(code, "TooManyRequests") || strings.Contains(msgLower, "too many requests"):
			kind = ErrKindRateLimit
		case strings.Contains(msgLower, "out of host capacity") || strings.Contains(msgLower, "out of capacity"):
			kind = ErrKindCapacity
		case status == 408 || status == 500 || status == 502 || status == 503 || status == 504 || (status >= 500 && status < 600):
			kind = ErrKindNetwork
		default:
			kind = ErrKindFatal
		}

		return &LaunchError{
			Kind:         kind,
			StatusCode:   status,
			Code:         code,
			Message:      msg,
			OpcRequestID: opcReqID,
			Err:          err,
		}
	}

	if errors.Is(err, context.Canceled) {
		return &LaunchError{
			Kind:    ErrKindFatal,
			Message: err.Error(),
			Err:     err,
		}
	}

	if isTransientNetworkError(err) {
		return &LaunchError{
			Kind:    ErrKindNetwork,
			Message: err.Error(),
			Err:     err,
		}
	}

	return &LaunchError{
		Kind:    ErrKindFatal,
		Message: err.Error(),
		Err:     err,
	}
}

func isTransientNetworkError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return !errors.Is(urlErr.Err, context.Canceled)
	}
	return false
}

func isFlexShape(shape string, ocpus, memoryInGBs float32) bool {
	trimmed := strings.TrimSpace(shape)
	if strings.EqualFold(trimmed, "VM.Standard.E2.1.Micro") {
		return false
	}
	if strings.HasSuffix(strings.ToLower(trimmed), ".flex") {
		return true
	}
	return ocpus > 0 && memoryInGBs > 0
}

func buildLaunchInstanceRequest(compartmentID string, preset config.Preset, ad string) core.LaunchInstanceRequest {
	noRetry := common.NoRetryPolicy()

	sourceDetails := core.InstanceSourceViaImageDetails{
		ImageId: common.String(preset.ImageID),
	}
	if preset.BootVolumeSizeInGBs > 0 {
		sourceDetails.BootVolumeSizeInGBs = common.Int64(preset.BootVolumeSizeInGBs)
	}

	details := core.LaunchInstanceDetails{
		AvailabilityDomain: common.String(ad),
		CompartmentId:      common.String(compartmentID),
		DisplayName:        common.String(preset.DisplayName),
		Shape:              common.String(preset.Shape),
		SourceDetails:      sourceDetails,
		CreateVnicDetails: &core.CreateVnicDetails{
			SubnetId:       common.String(preset.SubnetID),
			AssignPublicIp: common.Bool(preset.AssignPublicIP),
			DisplayName:    common.String(preset.DisplayName + "-vnic"),
		},
	}

	if isFlexShape(preset.Shape, preset.OCPUs, preset.MemoryInGBs) {
		details.ShapeConfig = &core.LaunchInstanceShapeConfigDetails{
			Ocpus:       common.Float32(preset.OCPUs),
			MemoryInGBs: common.Float32(preset.MemoryInGBs),
		}
	}

	if fd := strings.TrimSpace(preset.FaultDomain); fd != "" {
		details.FaultDomain = common.String(fd)
	}

	if sshKey := strings.TrimSpace(preset.SSHPublicKey); sshKey != "" {
		details.Metadata = map[string]string{
			"ssh_authorized_keys": sshKey,
		}
	}

	return core.LaunchInstanceRequest{
		LaunchInstanceDetails: details,
		RequestMetadata: common.RequestMetadata{
			RetryPolicy: &noRetry,
		},
	}
}

// LaunchInstance attempts a single LaunchInstance call with SDK retries explicitly disabled.
func (c *ociClient) LaunchInstance(ctx context.Context, preset config.Preset, ad string) (*config.SniperResult, error) {
	effectiveRegion, computeClient, _, _, err := c.clientsForRegion(preset.EffectiveRegion(c.region))
	if err != nil {
		return nil, ClassifyLaunchError(err)
	}

	req := buildLaunchInstanceRequest(c.cfg.EffectiveCompartment(), preset, ad)
	resp, err := computeClient.LaunchInstance(ctx, req)
	if err != nil {
		return nil, ClassifyLaunchError(err)
	}

	inst := resp.Instance
	displayName := derefString(inst.DisplayName)
	if displayName == "" {
		displayName = preset.DisplayName
	}
	shape := derefString(inst.Shape)
	if shape == "" {
		shape = preset.Shape
	}
	adName := derefString(inst.AvailabilityDomain)
	if adName == "" {
		adName = ad
	}
	ocpus := preset.OCPUs
	memGB := preset.MemoryInGBs
	if inst.ShapeConfig != nil {
		if inst.ShapeConfig.Ocpus != nil {
			ocpus = *inst.ShapeConfig.Ocpus
		}
		if inst.ShapeConfig.MemoryInGBs != nil {
			memGB = *inst.ShapeConfig.MemoryInGBs
		}
	}

	return &config.SniperResult{
		InstanceID:         derefString(inst.Id),
		DisplayName:        displayName,
		LifecycleState:     string(inst.LifecycleState),
		Region:             effectiveRegion,
		AvailabilityDomain: adName,
		Shape:              shape,
		OCPUs:              ocpus,
		MemoryInGBs:        memGB,
	}, nil
}

// FindAliveInstance returns the first non-terminated/non-terminating instance matching displayName.
func (c *ociClient) FindAliveInstance(ctx context.Context, compartmentID, displayName string) (*InstanceSummary, error) {
	effectiveCompartment := strings.TrimSpace(compartmentID)
	if effectiveCompartment == "" {
		effectiveCompartment = c.cfg.EffectiveCompartment()
	}

	instances, err := listAliveInstances(ctx, c.compute, c.network, effectiveCompartment, displayName)
	if err != nil {
		return nil, err
	}
	if len(instances) == 0 {
		return nil, nil
	}
	result := instances[0]
	return &result, nil
}

// WaitForInstanceIP polls GetInstance every 5 seconds until RUNNING (or timeout/cancel),
// then queries VNIC attachments to resolve public and private IP addresses.
func (c *ociClient) WaitForInstanceIP(ctx context.Context, instanceID string, timeout time.Duration) (lifecycleState, publicIP, privateIP string, err error) {
	waitCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		waitCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	compartmentID := c.cfg.EffectiveCompartment()

	checkOnce := func() (done bool, state string, checkErr error) {
		resp, getErr := c.compute.GetInstance(waitCtx, core.GetInstanceRequest{
			InstanceId: common.String(instanceID),
		})
		if getErr != nil {
			return false, "", getErr
		}
		if resp.Instance.CompartmentId != nil && *resp.Instance.CompartmentId != "" {
			compartmentID = *resp.Instance.CompartmentId
		}
		state = string(resp.Instance.LifecycleState)
		switch resp.Instance.LifecycleState {
		case core.InstanceLifecycleStateRunning:
			return true, state, nil
		case core.InstanceLifecycleStateTerminated, core.InstanceLifecycleStateTerminating:
			return true, state, fmt.Errorf("instance %s entered terminal state %s", instanceID, state)
		default:
			return false, state, nil
		}
	}

	done, state, checkErr := checkOnce()
	if state != "" {
		lifecycleState = state
	}
	if done {
		if checkErr != nil {
			return lifecycleState, "", "", checkErr
		}
		publicIP, privateIP = lookupInstanceIPs(waitCtx, c.compute, c.network, compartmentID, instanceID)
		return lifecycleState, publicIP, privateIP, nil
	}

	ticker := time.NewTicker(waitInstancePollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-waitCtx.Done():
			return lifecycleState, publicIP, privateIP, waitCtx.Err()
		case <-ticker.C:
			done, state, checkErr = checkOnce()
			if state != "" {
				lifecycleState = state
			}
			if done {
				if checkErr != nil {
					return lifecycleState, "", "", checkErr
				}
				publicIP, privateIP = lookupInstanceIPs(waitCtx, c.compute, c.network, compartmentID, instanceID)
				return lifecycleState, publicIP, privateIP, nil
			}
		}
	}
}

// TestConnection verifies OCI API credentials by fetching tenancy metadata and listing alive instances.
func (c *ociClient) TestConnection(ctx context.Context) (*TestConnectionResult, error) {
	tenancyResp, err := c.identity.GetTenancy(ctx, identity.GetTenancyRequest{
		TenancyId: common.String(c.cfg.TenancyOCID),
	})
	if err != nil {
		return nil, fmt.Errorf("get tenancy: %w", err)
	}

	instances, err := listAliveInstances(ctx, c.compute, c.network, c.cfg.EffectiveCompartment(), "")
	if err != nil {
		return nil, fmt.Errorf("list instances: %w", err)
	}

	return &TestConnectionResult{
		TenancyName: derefString(tenancyResp.Name),
		Region:      c.region,
		Instances:   instances,
	}, nil
}

// Discover queries availability domains, subnets, images, and alive instances for the given region and compartment.
func (c *ociClient) Discover(ctx context.Context, region, shape, compartmentID string) (*DiscoverResult, error) {
	effectiveRegion, computeClient, networkClient, identityClient, err := c.clientsForRegion(region)
	if err != nil {
		return nil, err
	}

	effectiveCompartment := strings.TrimSpace(compartmentID)
	if effectiveCompartment == "" {
		effectiveCompartment = c.cfg.EffectiveCompartment()
	}

	ads, err := listAvailabilityDomains(ctx, identityClient, effectiveCompartment)
	if err != nil {
		return nil, fmt.Errorf("list availability domains: %w", err)
	}

	subnets, err := listSubnets(ctx, networkClient, effectiveCompartment)
	if err != nil {
		return nil, fmt.Errorf("list subnets: %w", err)
	}

	images, err := listImages(ctx, computeClient, effectiveCompartment, strings.TrimSpace(shape), defaultMaxDiscoveredImages)
	if err != nil {
		return nil, fmt.Errorf("list images: %w", err)
	}

	instances, err := listAliveInstances(ctx, computeClient, networkClient, effectiveCompartment, "")
	if err != nil {
		return nil, fmt.Errorf("list instances: %w", err)
	}

	return &DiscoverResult{
		Region:              effectiveRegion,
		AvailabilityDomains: ads,
		FaultDomains:        []string{"FAULT-DOMAIN-1", "FAULT-DOMAIN-2", "FAULT-DOMAIN-3"},
		Subnets:             subnets,
		Images:              images,
		Instances:           instances,
	}, nil
}

// Preflight runs structured validation checks against OCI and the preset configuration before sniping.
func (c *ociClient) Preflight(ctx context.Context, preset config.Preset) (*PreflightResult, error) {
	checks := make([]PreflightCheck, 0, 6)
	effectiveCompartment := c.cfg.EffectiveCompartment()

	effectiveRegion, computeClient, networkClient, identityClient, clientErr := c.clientsForRegion(preset.EffectiveRegion(c.region))
	if clientErr != nil {
		checks = append(checks, PreflightCheck{
			Name:    "OCI Credentials & Tenancy",
			Passed:  false,
			Message: clientErr.Error(),
		})
		return &PreflightResult{Passed: false, Checks: checks}, nil
	}

	// 1. OCI credentials & tenancy
	tenancyResp, err := identityClient.GetTenancy(ctx, identity.GetTenancyRequest{
		TenancyId: common.String(c.cfg.TenancyOCID),
	})
	if err != nil {
		checks = append(checks, PreflightCheck{
			Name:    "OCI Credentials & Tenancy",
			Passed:  false,
			Message: fmt.Sprintf("Failed to authenticate with OCI: %v", err),
		})
	} else {
		checks = append(checks, PreflightCheck{
			Name:    "OCI Credentials & Tenancy",
			Passed:  true,
			Message: fmt.Sprintf("Authenticated to tenancy %q in region %s", derefString(tenancyResp.Name), effectiveRegion),
		})
	}

	// 2. Region & Availability Domains
	ads, err := listAvailabilityDomains(ctx, identityClient, effectiveCompartment)
	if err != nil {
		checks = append(checks, PreflightCheck{
			Name:    "Region & Availability Domains",
			Passed:  false,
			Message: fmt.Sprintf("Failed to list availability domains in %s: %v", effectiveRegion, err),
		})
	} else if len(preset.AvailabilityDomains) == 0 {
		checks = append(checks, PreflightCheck{
			Name:    "Region & Availability Domains",
			Passed:  false,
			Message: fmt.Sprintf("No availability domains configured (available in %s: %s)", effectiveRegion, strings.Join(ads, ", ")),
		})
	} else {
		validADs := make(map[string]struct{}, len(ads))
		for _, ad := range ads {
			validADs[ad] = struct{}{}
		}
		var invalid []string
		for _, configuredAD := range preset.AvailabilityDomains {
			if _, ok := validADs[configuredAD]; !ok {
				invalid = append(invalid, configuredAD)
			}
		}
		if len(invalid) > 0 {
			checks = append(checks, PreflightCheck{
				Name:    "Region & Availability Domains",
				Passed:  false,
				Message: fmt.Sprintf("Invalid availability domain(s) for region %s: %s", effectiveRegion, strings.Join(invalid, ", ")),
			})
		} else {
			checks = append(checks, PreflightCheck{
				Name:    "Region & Availability Domains",
				Passed:  true,
				Message: fmt.Sprintf("Verified %d availability domain(s) in region %s", len(preset.AvailabilityDomains), effectiveRegion),
			})
		}
	}

	// 3. Subnet exists
	if strings.TrimSpace(preset.SubnetID) == "" {
		checks = append(checks, PreflightCheck{
			Name:    "Subnet",
			Passed:  false,
			Message: "subnet_id is empty",
		})
	} else {
		subnetResp, err := networkClient.GetSubnet(ctx, core.GetSubnetRequest{
			SubnetId: common.String(preset.SubnetID),
		})
		if err != nil {
			checks = append(checks, PreflightCheck{
				Name:    "Subnet",
				Passed:  false,
				Message: fmt.Sprintf("Subnet lookup failed: %v", err),
			})
		} else if preset.AssignPublicIP && derefBool(subnetResp.ProhibitPublicIpOnVnic) {
			checks = append(checks, PreflightCheck{
				Name:    "Subnet",
				Passed:  false,
				Message: fmt.Sprintf("Subnet %q prohibits public IPs, but assign_public_ip is enabled", derefString(subnetResp.DisplayName)),
			})
		} else {
			checks = append(checks, PreflightCheck{
				Name:    "Subnet",
				Passed:  true,
				Message: fmt.Sprintf("Subnet %q (%s) is accessible", derefString(subnetResp.DisplayName), derefString(subnetResp.CidrBlock)),
			})
		}
	}

	// 4. Image exists
	if strings.TrimSpace(preset.ImageID) == "" {
		checks = append(checks, PreflightCheck{
			Name:    "Image",
			Passed:  false,
			Message: "image_id is empty",
		})
	} else {
		imageResp, err := computeClient.GetImage(ctx, core.GetImageRequest{
			ImageId: common.String(preset.ImageID),
		})
		if err != nil {
			checks = append(checks, PreflightCheck{
				Name:    "Image",
				Passed:  false,
				Message: fmt.Sprintf("Image lookup failed: %v", err),
			})
		} else {
			checks = append(checks, PreflightCheck{
				Name:    "Image",
				Passed:  true,
				Message: fmt.Sprintf("Image %q (%s %s) is available", derefString(imageResp.DisplayName), derefString(imageResp.OperatingSystem), derefString(imageResp.OperatingSystemVersion)),
			})
		}
	}

	// 5. SSH public key syntax (if set)
	if err := validateSSHAuthorizedKeys(preset.SSHPublicKey); err != nil {
		checks = append(checks, PreflightCheck{
			Name:    "SSH Public Key",
			Passed:  false,
			Message: err.Error(),
		})
	} else if strings.TrimSpace(preset.SSHPublicKey) == "" {
		checks = append(checks, PreflightCheck{
			Name:    "SSH Public Key",
			Passed:  true,
			Message: "No SSH public key configured (optional)",
		})
	} else {
		checks = append(checks, PreflightCheck{
			Name:    "SSH Public Key",
			Passed:  true,
			Message: "SSH public key syntax is valid",
		})
	}

	// 6. Existing alive instance with preset.DisplayName
	if strings.TrimSpace(preset.DisplayName) == "" {
		checks = append(checks, PreflightCheck{
			Name:    "Existing Instance",
			Passed:  false,
			Message: "display_name is empty",
		})
	} else {
		alive, err := listAliveInstances(ctx, computeClient, networkClient, effectiveCompartment, preset.DisplayName)
		if err != nil {
			checks = append(checks, PreflightCheck{
				Name:    "Existing Instance",
				Passed:  false,
				Message: fmt.Sprintf("Failed to check existing instances: %v", err),
			})
		} else if len(alive) > 0 {
			checks = append(checks, PreflightCheck{
				Name:    "Existing Instance",
				Passed:  false,
				Message: fmt.Sprintf("Alive instance %q (%s) already exists in state %s", alive[0].DisplayName, alive[0].ID, alive[0].LifecycleState),
			})
		} else {
			checks = append(checks, PreflightCheck{
				Name:    "Existing Instance",
				Passed:  true,
				Message: fmt.Sprintf("No existing alive instance named %q", preset.DisplayName),
			})
		}
	}

	allPassed := true
	for _, chk := range checks {
		if !chk.Passed {
			allPassed = false
			break
		}
	}

	return &PreflightResult{
		Passed: allPassed,
		Checks: checks,
	}, nil
}

func validateSSHAuthorizedKeys(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	for i, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line)); err != nil {
			return fmt.Errorf("invalid SSH public key on line %d: %w", i+1, err)
		}
	}
	return nil
}

func listAvailabilityDomains(ctx context.Context, identityClient identity.IdentityClient, compartmentID string) ([]string, error) {
	resp, err := identityClient.ListAvailabilityDomains(ctx, identity.ListAvailabilityDomainsRequest{
		CompartmentId: common.String(compartmentID),
	})
	if err != nil {
		return nil, err
	}
	ads := make([]string, 0, len(resp.Items))
	for _, item := range resp.Items {
		if name := derefString(item.Name); name != "" {
			ads = append(ads, name)
		}
	}
	return ads, nil
}

func listSubnets(ctx context.Context, networkClient core.VirtualNetworkClient, compartmentID string) ([]SubnetItem, error) {
	subnets := make([]SubnetItem, 0)
	var page *string

	for {
		resp, err := networkClient.ListSubnets(ctx, core.ListSubnetsRequest{
			CompartmentId: common.String(compartmentID),
			Page:          page,
		})
		if err != nil {
			return nil, err
		}

		for _, s := range resp.Items {
			if s.LifecycleState == core.SubnetLifecycleStateTerminated || s.LifecycleState == core.SubnetLifecycleStateTerminating {
				continue
			}
			subnets = append(subnets, SubnetItem{
				ID:               derefString(s.Id),
				DisplayName:      derefString(s.DisplayName),
				CIDRBlock:        derefString(s.CidrBlock),
				VcnID:            derefString(s.VcnId),
				ProhibitPublicIP: derefBool(s.ProhibitPublicIpOnVnic),
			})
		}

		if resp.OpcNextPage == nil || *resp.OpcNextPage == "" {
			break
		}
		page = resp.OpcNextPage
	}

	sortSubnets(subnets)
	return subnets, nil
}

func sortSubnets(subnets []SubnetItem) {
	sort.SliceStable(subnets, func(i, j int) bool {
		if subnets[i].ProhibitPublicIP != subnets[j].ProhibitPublicIP {
			return !subnets[i].ProhibitPublicIP
		}
		return strings.ToLower(subnets[i].DisplayName) < strings.ToLower(subnets[j].DisplayName)
	})
}

func listImages(ctx context.Context, computeClient core.ComputeClient, compartmentID, shape string, limit int) ([]ImageItem, error) {
	type timedImage struct {
		item        ImageItem
		timeCreated time.Time
	}

	collected := make([]timedImage, 0)
	var page *string
	pageLimit := 100

	for {
		req := core.ListImagesRequest{
			CompartmentId:  common.String(compartmentID),
			SortBy:         core.ListImagesSortByTimecreated,
			SortOrder:      core.ListImagesSortOrderDesc,
			LifecycleState: core.ImageLifecycleStateAvailable,
			Limit:          common.Int(pageLimit),
			Page:           page,
		}
		if shape != "" {
			req.Shape = common.String(shape)
		}

		resp, err := computeClient.ListImages(ctx, req)
		if err != nil {
			return nil, err
		}

		for _, img := range resp.Items {
			var created time.Time
			var createdStr string
			if img.TimeCreated != nil {
				created = img.TimeCreated.Time.UTC()
				createdStr = created.Format(time.RFC3339)
			}
			collected = append(collected, timedImage{
				item: ImageItem{
					ID:                     derefString(img.Id),
					DisplayName:            derefString(img.DisplayName),
					OperatingSystem:        derefString(img.OperatingSystem),
					OperatingSystemVersion: derefString(img.OperatingSystemVersion),
					TimeCreated:            createdStr,
				},
				timeCreated: created,
			})
		}

		if resp.OpcNextPage == nil || *resp.OpcNextPage == "" || (limit > 0 && len(collected) >= limit) {
			break
		}
		page = resp.OpcNextPage
	}

	sort.SliceStable(collected, func(i, j int) bool {
		return collected[i].timeCreated.After(collected[j].timeCreated)
	})

	if limit > 0 && len(collected) > limit {
		collected = collected[:limit]
	}

	result := make([]ImageItem, len(collected))
	for i, c := range collected {
		result[i] = c.item
	}
	return result, nil
}

func listAliveInstances(ctx context.Context, computeClient core.ComputeClient, networkClient core.VirtualNetworkClient, compartmentID, displayName string) ([]InstanceSummary, error) {
	instances := make([]InstanceSummary, 0)
	var page *string

	for {
		req := core.ListInstancesRequest{
			CompartmentId: common.String(compartmentID),
			Page:          page,
		}
		if strings.TrimSpace(displayName) != "" {
			req.DisplayName = common.String(displayName)
		}

		resp, err := computeClient.ListInstances(ctx, req)
		if err != nil {
			return nil, err
		}

		for _, inst := range resp.Items {
			if inst.LifecycleState == core.InstanceLifecycleStateTerminated ||
				inst.LifecycleState == core.InstanceLifecycleStateTerminating {
				continue
			}

			instID := derefString(inst.Id)
			pubIP, privIP := lookupInstanceIPs(ctx, computeClient, networkClient, compartmentID, instID)

			instances = append(instances, InstanceSummary{
				ID:                 instID,
				DisplayName:        derefString(inst.DisplayName),
				LifecycleState:     string(inst.LifecycleState),
				Shape:              derefString(inst.Shape),
				AvailabilityDomain: derefString(inst.AvailabilityDomain),
				PublicIP:           pubIP,
				PrivateIP:          privIP,
			})
		}

		if resp.OpcNextPage == nil || *resp.OpcNextPage == "" {
			break
		}
		page = resp.OpcNextPage
	}

	return instances, nil
}

func lookupInstanceIPs(ctx context.Context, computeClient core.ComputeClient, networkClient core.VirtualNetworkClient, compartmentID, instanceID string) (publicIP, privateIP string) {
	if instanceID == "" {
		return "", ""
	}
	attachResp, err := computeClient.ListVnicAttachments(ctx, core.ListVnicAttachmentsRequest{
		CompartmentId: common.String(compartmentID),
		InstanceId:    common.String(instanceID),
	})
	if err != nil {
		return "", ""
	}

	var fallbackPub, fallbackPriv string
	for _, att := range attachResp.Items {
		if att.VnicId == nil || *att.VnicId == "" {
			continue
		}
		if att.LifecycleState == core.VnicAttachmentLifecycleStateDetached ||
			att.LifecycleState == core.VnicAttachmentLifecycleStateDetaching {
			continue
		}

		vnicResp, err := networkClient.GetVnic(ctx, core.GetVnicRequest{
			VnicId: att.VnicId,
		})
		if err != nil {
			continue
		}
		pub := derefString(vnicResp.PublicIp)
		priv := derefString(vnicResp.PrivateIp)
		if derefBool(vnicResp.IsPrimary) {
			return pub, priv
		}
		if fallbackPub == "" && fallbackPriv == "" {
			fallbackPub, fallbackPriv = pub, priv
		}
	}

	return fallbackPub, fallbackPriv
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func derefBool(b *bool) bool {
	if b == nil {
		return false
	}
	return *b
}
