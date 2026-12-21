package oci

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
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
	waitInstancePollInterval   = 15 * time.Second
	waitInstanceInitialDelay   = 10 * time.Second
	maxPaginationPages         = 5
	testConnectionMaxIPFetch   = 5
)

// SubnetItem represents a discovered OCI subnet.
type SubnetItem struct {
	ID               string `json:"id"`
	DisplayName      string `json:"display_name"`
	CIDRBlock        string `json:"cidr_block"`
	IPv6CIDRBlock    string `json:"ipv6_cidr_block,omitempty"`
	SupportsIPv6     bool   `json:"supports_ipv6"`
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

// InstanceSummary summarizes an OCI compute instance, its current shape specs, and primary IP addresses.
type InstanceSummary struct {
	ID                 string  `json:"id"`
	DisplayName        string  `json:"display_name"`
	LifecycleState     string  `json:"lifecycle_state"`
	Shape              string  `json:"shape"`
	OCPUs              float32 `json:"ocpus,omitempty"`
	MemoryInGBs        float32 `json:"memory_in_gbs,omitempty"`
	AvailabilityDomain string  `json:"availability_domain"`
	PublicIP           string  `json:"public_ip"`
	PrivateIP          string  `json:"private_ip"`
	IPv6Address        string  `json:"ipv6_address,omitempty"`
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
	FromCache           bool              `json:"from_cache"`
	CachedUntil         *time.Time        `json:"cached_until,omitempty"`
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
	ErrKindBudget    LaunchErrorKind = "budget"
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
	RetryAfter   time.Duration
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
	GetInstanceSummary(ctx context.Context, instanceID string) (*InstanceSummary, error)
	LaunchInstance(ctx context.Context, preset config.Preset, ad string) (*config.SniperResult, error)
	UpgradeInstance(ctx context.Context, preset config.Preset) (*config.SniperResult, error)
	WaitForInstanceIP(ctx context.Context, instanceID string, timeout time.Duration) (lifecycleState, publicIP, privateIP, ipv6 string, err error)
	Preflight(ctx context.Context, preset config.Preset) (*PreflightResult, error)
	TestConnection(ctx context.Context) (*TestConnectionResult, error)
	Discover(ctx context.Context, region, shape, compartmentID string) (*DiscoverResult, error)
	DiscoverWithOptions(ctx context.Context, region, shape, compartmentID string, forceRefresh bool) (*DiscoverResult, error)
}

type ociClient struct {
	cfg      config.OCIConfig
	region   string
	keyPEM   string
	compute  core.ComputeClient
	network  core.VirtualNetworkClient
	identity identity.IdentityClient
	guard    *RateGuard
}

// NewClient constructs a live OCI Client from OCIConfig and an optional region override.
func NewClient(cfg config.OCIConfig, regionOverride string) (Client, error) {
	return NewClientWithGuard(cfg, regionOverride, nil)
}

// FormatFriendlyError converts OCI SDK, network, rate-guard, and config errors into concise Chinese messages.
func FormatFriendlyError(err error) string {
	if err == nil {
		return ""
	}
	var rgErr *RateGuardError
	if errors.As(err, &rgErr) && rgErr != nil {
		return rgErr.Reason
	}
	le := ClassifyLaunchError(err)
	if le == nil {
		return err.Error()
	}
	return FormatFriendlyDetails(le.Kind, le.StatusCode, le.Code, le.Message, err)
}

// FormatFriendlyDetails formats classified OCI/network error attributes into plain Chinese.
func FormatFriendlyDetails(kind LaunchErrorKind, statusCode int, code, message string, rawErr error) string {
	msg := strings.TrimSpace(message)
	if msg == "" && rawErr != nil {
		msg = strings.TrimSpace(rawErr.Error())
	}
	msgLower := strings.ToLower(msg)
	codeLower := strings.ToLower(strings.TrimSpace(code))

	hasChinese := func(s string) bool {
		for _, r := range s {
			if r >= 0x4e00 && r <= 0x9fff {
				return true
			}
		}
		return false
	}

	switch kind {
	case ErrKindCapacity:
		return "当前可用区暂时缺货（暂无可用实例容量），将继续自动重试"
	case ErrKindRateLimit:
		if hasChinese(msg) {
			return msg
		}
		return "触发甲骨文接口限流（请求过于频繁），已自动进入冷静期等待"
	case ErrKindBudget:
		if hasChinese(msg) {
			return msg
		}
		return "已达每小时安全请求上限，暂停等待配额恢复"
	case ErrKindNetwork:
		if statusCode >= 500 && statusCode < 600 {
			return fmt.Sprintf("甲骨文服务器暂时繁忙（HTTP %d），稍后自动重试", statusCode)
		}
		if statusCode == 408 || strings.Contains(msgLower, "timeout") || strings.Contains(msgLower, "deadline exceeded") {
			return "连接甲骨文服务器超时，请检查网络，稍后自动重试"
		}
		if strings.Contains(msgLower, "eof") || strings.Contains(msgLower, "connection reset") || strings.Contains(msgLower, "connection refused") || strings.Contains(msgLower, "no such host") {
			return "与甲骨文服务器的网络连接中断，稍后自动重试"
		}
		if hasChinese(msg) {
			return msg
		}
		return "网络请求异常，请检查网络连接，稍后自动重试"
	default:
		if hasChinese(msg) {
			return msg
		}
		if statusCode == 401 || codeLower == "notauthenticated" {
			return "甲骨文身份认证失败（401），请检查 User OCID、指纹、私钥或私钥密码"
		}
		if statusCode == 403 || codeLower == "notauthorized" {
			return "无权访问目标资源（403），请检查账号权限或所在区域"
		}
		if statusCode == 404 || codeLower == "notfound" || codeLower == "notauthorizedornotfound" {
			return "找不到目标资源或无权访问（404），请重新拉取并检查区域、子网或系统镜像"
		}
		if strings.Contains(codeLower, "limitexceeded") || strings.Contains(msgLower, "limit exceeded") || strings.Contains(msgLower, "service limit") {
			return "账号资源配额已满，请检查免费额度或清理已有实例和引导卷"
		}
		if statusCode == 409 || codeLower == "conflict" {
			return "资源状态冲突（409），请检查是否已有同名实例或自定义内网 IP 已被占用"
		}
		if statusCode == 400 || codeLower == "invalidparameter" {
			switch {
			case strings.Contains(msgLower, "ipv6"):
				return "IPv6 参数校验失败，请确认所选子网已开启 IPv6，或关闭 IPv6 开关"
			case strings.Contains(msgLower, "ssh"):
				return "SSH 公钥格式无效，请检查公钥内容"
			case strings.Contains(msgLower, "subnet"):
				return "子网配置无效，请重新拉取并选择子网"
			case strings.Contains(msgLower, "image"):
				return "系统镜像无效或与所选实例规格不兼容，请重新选择镜像"
			case strings.Contains(msgLower, "availability") || strings.Contains(msgLower, "domain"):
				return "可用区 (AD) 配置无效，请重新拉取可用区"
			case strings.Contains(msgLower, "shape") || strings.Contains(msgLower, "ocpu") || strings.Contains(msgLower, "memory") || strings.Contains(msgLower, "boot"):
				return "实例规格（OCPU、内存或引导卷）参数无效，请检查配置"
			case strings.Contains(msgLower, "hostname"):
				return "主机名标签 (Hostname) 格式无效，请仅使用字母、数字和短横线"
			case strings.Contains(msgLower, "privateip") || strings.Contains(msgLower, "private ip"):
				return "自定义内网 IP 无效或不在所选子网网段内"
			default:
				return "请求参数校验失败（400），请检查方案配置是否完整正确"
			}
		}
		if errors.Is(rawErr, context.Canceled) || strings.Contains(msgLower, "context canceled") {
			return "操作已取消"
		}
		if statusCode > 0 {
			return fmt.Sprintf("甲骨文接口返回错误（HTTP %d），请检查账号状态与配置", statusCode)
		}
		return "操作失败，请检查配置与网络连接"
	}
}

// NewClientWithGuard constructs a live OCI Client protected by an optional global RateGuard.
func NewClientWithGuard(cfg config.OCIConfig, regionOverride string, guard *RateGuard) (Client, error) {
	region := strings.TrimSpace(regionOverride)
	if region == "" {
		region = strings.TrimSpace(cfg.Region)
	}
	if strings.TrimSpace(cfg.TenancyOCID) == "" {
		return nil, fmt.Errorf("请先填写租户 Tenancy OCID")
	}
	if strings.TrimSpace(cfg.UserOCID) == "" {
		return nil, fmt.Errorf("请先填写用户 User OCID")
	}
	if strings.TrimSpace(cfg.Fingerprint) == "" {
		return nil, fmt.Errorf("请先填写 API 密钥指纹 (Fingerprint)")
	}
	if region == "" {
		return nil, fmt.Errorf("请先选择目标区域 (Region)")
	}
	if strings.TrimSpace(cfg.KeyFilePath) == "" {
		return nil, fmt.Errorf("请先上传 OCI API 私钥文件")
	}

	keyBytes, err := os.ReadFile(cfg.KeyFilePath)
	if err != nil {
		return nil, fmt.Errorf("读取 OCI 私钥文件失败，请重新上传私钥")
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
		guard:    guard,
	}, nil
}

func (c *ociClient) beforeCall(ctx context.Context, category string) error {
	if c.guard == nil {
		return nil
	}
	return c.guard.Acquire(ctx, category)
}

func (c *ociClient) observeErr(err error) {
	if err == nil || c.guard == nil {
		return
	}
	var rgErr *RateGuardError
	if errors.As(err, &rgErr) {
		return
	}
	if classified := ClassifyLaunchError(err); classified != nil && classified.Kind == ErrKindRateLimit {
		c.guard.TriggerGlobal429(0)
	}
}

// newDirectHTTPClient builds an *http.Client that strictly bypasses all HTTP/HTTPS/SOCKS
// proxy environment variables (HTTP_PROXY, HTTPS_PROXY, ALL_PROXY) and any external proxy.
func newDirectHTTPClient() *http.Client {
	var transport *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		transport = base.Clone()
	} else {
		transport = &http.Transport{
			DialContext: (&net.Dialer{
				Timeout:   30 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
	}
	transport.Proxy = nil
	return &http.Client{
		Transport: transport,
		Timeout:   60 * time.Second,
	}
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

	noRetry := common.NoRetryPolicy()
	customCfg := common.CustomClientConfiguration{
		RetryPolicy: &noRetry,
	}
	computeClient.SetCustomClientConfiguration(customCfg)
	networkClient.SetCustomClientConfiguration(customCfg)
	identityClient.SetCustomClientConfiguration(customCfg)

	directClient := newDirectHTTPClient()
	computeClient.HTTPClient = directClient
	networkClient.HTTPClient = directClient
	identityClient.HTTPClient = directClient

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

// ClassifyLaunchError classifies an error from LaunchInstance into capacity, rate_limit, budget, network, or fatal.
func ClassifyLaunchError(err error) *LaunchError {
	if err == nil {
		return nil
	}
	var existing *LaunchError
	if errors.As(err, &existing) {
		return existing
	}

	var rgErr *RateGuardError
	if errors.As(err, &rgErr) {
		kind := ErrKindFatal
		switch {
		case rgErr.Is429:
			kind = ErrKindRateLimit
		case rgErr.IsBudget:
			kind = ErrKindBudget
		case rgErr.IsCooldown:
			kind = ErrKindFatal
		}
		return &LaunchError{
			Kind:       kind,
			Message:    rgErr.Reason,
			RetryAfter: rgErr.RetryAfter,
			Err:        err,
		}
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
	if preset.BootVolumeVpusPerGB >= 10 {
		sourceDetails.BootVolumeVpusPerGB = common.Int64(preset.BootVolumeVpusPerGB)
	}

	vnicDetails := &core.CreateVnicDetails{
		SubnetId:       common.String(preset.SubnetID),
		AssignPublicIp: common.Bool(preset.AssignPublicIP),
		DisplayName:    common.String(preset.DisplayName + "-vnic"),
	}
	if preset.AssignIPv6IP {
		vnicDetails.AssignIpv6Ip = common.Bool(true)
	}
	if preset.AssignPrivateDNSRecord {
		vnicDetails.AssignPrivateDnsRecord = common.Bool(true)
	}
	if hl := strings.TrimSpace(preset.HostnameLabel); hl != "" {
		vnicDetails.HostnameLabel = common.String(hl)
		vnicDetails.AssignPrivateDnsRecord = common.Bool(true)
	}
	if privIP := strings.TrimSpace(preset.PrivateIP); privIP != "" {
		vnicDetails.PrivateIp = common.String(privIP)
	}
	if len(preset.NsgIDs) > 0 {
		nsgs := make([]string, 0, len(preset.NsgIDs))
		for _, id := range preset.NsgIDs {
			if trimmed := strings.TrimSpace(id); trimmed != "" {
				nsgs = append(nsgs, trimmed)
			}
		}
		if len(nsgs) > 0 {
			vnicDetails.NsgIds = nsgs
		}
	}

	details := core.LaunchInstanceDetails{
		AvailabilityDomain: common.String(ad),
		CompartmentId:      common.String(compartmentID),
		DisplayName:        common.String(preset.DisplayName),
		Shape:              common.String(preset.Shape),
		SourceDetails:      sourceDetails,
		CreateVnicDetails:  vnicDetails,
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

	if preset.IsPvEncryptionInTransitEnabled {
		details.IsPvEncryptionInTransitEnabled = common.Bool(true)
	}

	if preset.DisableLegacyIMDS {
		details.InstanceOptions = &core.InstanceOptions{
			AreLegacyImdsEndpointsDisabled: common.Bool(true),
		}
	}

	metadata := make(map[string]string)
	if sshKey := strings.TrimSpace(preset.SSHPublicKey); sshKey != "" {
		metadata["ssh_authorized_keys"] = sshKey
	}
	if strings.TrimSpace(preset.CloudInitScript) != "" {
		metadata["user_data"] = base64.StdEncoding.EncodeToString([]byte(preset.CloudInitScript))
	}
	if len(metadata) > 0 {
		details.Metadata = metadata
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

	if err := c.beforeCall(ctx, CategoryLaunch); err != nil {
		return nil, ClassifyLaunchError(err)
	}

	req := buildLaunchInstanceRequest(c.cfg.EffectiveCompartment(), preset, ad)
	resp, err := computeClient.LaunchInstance(ctx, req)
	if err != nil {
		c.observeErr(err)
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

func buildUpdateInstanceRequest(preset config.Preset) core.UpdateInstanceRequest {
	noRetry := common.NoRetryPolicy()
	details := core.UpdateInstanceDetails{}
	if shape := strings.TrimSpace(preset.Shape); shape != "" {
		details.Shape = common.String(shape)
	}
	if isFlexShape(preset.Shape, preset.OCPUs, preset.MemoryInGBs) {
		details.ShapeConfig = &core.UpdateInstanceShapeConfigDetails{
			Ocpus:       common.Float32(preset.OCPUs),
			MemoryInGBs: common.Float32(preset.MemoryInGBs),
		}
	}
	return core.UpdateInstanceRequest{
		InstanceId:            common.String(strings.TrimSpace(preset.TargetInstanceID)),
		UpdateInstanceDetails: details,
		RequestMetadata: common.RequestMetadata{
			RetryPolicy: &noRetry,
		},
	}
}

// GetInstanceSummary fetches current lifecycle state and shape specs for a specific instance ID.
func (c *ociClient) GetInstanceSummary(ctx context.Context, instanceID string) (*InstanceSummary, error) {
	id := strings.TrimSpace(instanceID)
	if id == "" {
		return nil, ClassifyLaunchError(fmt.Errorf("目标实例 OCID 不能为空"))
	}
	if err := c.beforeCall(ctx, CategoryInstanceCheck); err != nil {
		return nil, ClassifyLaunchError(err)
	}
	resp, err := c.compute.GetInstance(ctx, core.GetInstanceRequest{
		InstanceId: common.String(id),
	})
	if err != nil {
		c.observeErr(err)
		return nil, ClassifyLaunchError(err)
	}
	inst := resp.Instance
	var ocpus, memGB float32
	if inst.ShapeConfig != nil {
		if inst.ShapeConfig.Ocpus != nil {
			ocpus = *inst.ShapeConfig.Ocpus
		}
		if inst.ShapeConfig.MemoryInGBs != nil {
			memGB = *inst.ShapeConfig.MemoryInGBs
		}
	}
	return &InstanceSummary{
		ID:                 derefString(inst.Id),
		DisplayName:        derefString(inst.DisplayName),
		LifecycleState:     string(inst.LifecycleState),
		Shape:              derefString(inst.Shape),
		OCPUs:              ocpus,
		MemoryInGBs:        memGB,
		AvailabilityDomain: derefString(inst.AvailabilityDomain),
	}, nil
}

// UpgradeInstance attempts a single in-place UpdateInstance shape resize with SDK retries disabled.
func (c *ociClient) UpgradeInstance(ctx context.Context, preset config.Preset) (*config.SniperResult, error) {
	if strings.TrimSpace(preset.TargetInstanceID) == "" {
		return nil, ClassifyLaunchError(fmt.Errorf("未选择要原地升级的目标实例 OCID"))
	}
	effectiveRegion, computeClient, _, _, err := c.clientsForRegion(preset.EffectiveRegion(c.region))
	if err != nil {
		return nil, ClassifyLaunchError(err)
	}

	if err := c.beforeCall(ctx, CategoryLaunch); err != nil {
		return nil, ClassifyLaunchError(err)
	}

	req := buildUpdateInstanceRequest(preset)
	resp, err := computeClient.UpdateInstance(ctx, req)
	if err != nil {
		c.observeErr(err)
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
	ocpus := preset.OCPUs
	memGB := preset.MemoryInGBs
	if inst.ShapeConfig != nil {
		if inst.ShapeConfig.Ocpus != nil && *inst.ShapeConfig.Ocpus > 0 {
			ocpus = *inst.ShapeConfig.Ocpus
		}
		if inst.ShapeConfig.MemoryInGBs != nil && *inst.ShapeConfig.MemoryInGBs > 0 {
			memGB = *inst.ShapeConfig.MemoryInGBs
		}
	}

	return &config.SniperResult{
		InstanceID:         derefString(inst.Id),
		DisplayName:        displayName,
		LifecycleState:     string(inst.LifecycleState),
		Region:             effectiveRegion,
		AvailabilityDomain: derefString(inst.AvailabilityDomain),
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

	instances, err := c.listAliveInstances(ctx, c.compute, c.network, effectiveCompartment, displayName, false, CategoryInstanceCheck)
	if err != nil {
		return nil, err
	}
	if len(instances) == 0 {
		return nil, nil
	}
	result := instances[0]
	pubIP, privIP, ipv6 := c.lookupInstanceIPs(ctx, c.compute, c.network, effectiveCompartment, result.ID, CategoryInstanceCheck, true)
	result.PublicIP = pubIP
	result.PrivateIP = privIP
	result.IPv6Address = ipv6
	return &result, nil
}

// WaitForInstanceIP polls GetInstance every 15 seconds until RUNNING (or timeout/cancel),
// then queries VNIC attachments to resolve public, private, and IPv6 addresses.
func (c *ociClient) WaitForInstanceIP(ctx context.Context, instanceID string, timeout time.Duration) (lifecycleState, publicIP, privateIP, ipv6 string, err error) {
	waitCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		waitCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	if timeout == 0 || timeout > waitInstancePollInterval {
		timer := time.NewTimer(waitInstanceInitialDelay)
		select {
		case <-waitCtx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return "", "", "", "", waitCtx.Err()
		case <-timer.C:
		}
	}

	compartmentID := c.cfg.EffectiveCompartment()

	checkOnce := func() (done bool, state string, checkErr error) {
		if guardErr := c.beforeCall(waitCtx, CategoryIPWait); guardErr != nil {
			if errors.Is(guardErr, context.Canceled) || errors.Is(guardErr, context.DeadlineExceeded) {
				return true, "", guardErr
			}
			return false, "", guardErr
		}
		resp, getErr := c.compute.GetInstance(waitCtx, core.GetInstanceRequest{
			InstanceId: common.String(instanceID),
		})
		if getErr != nil {
			c.observeErr(getErr)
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
			return lifecycleState, "", "", "", checkErr
		}
		publicIP, privateIP, ipv6 = c.lookupInstanceIPs(waitCtx, c.compute, c.network, compartmentID, instanceID, CategoryIPWait, true)
		return lifecycleState, publicIP, privateIP, ipv6, nil
	}

	ticker := time.NewTicker(waitInstancePollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-waitCtx.Done():
			return lifecycleState, publicIP, privateIP, ipv6, waitCtx.Err()
		case <-ticker.C:
			done, state, checkErr = checkOnce()
			if state != "" {
				lifecycleState = state
			}
			if done {
				if checkErr != nil {
					return lifecycleState, "", "", "", checkErr
				}
				publicIP, privateIP, ipv6 = c.lookupInstanceIPs(waitCtx, c.compute, c.network, compartmentID, instanceID, CategoryIPWait, true)
				return lifecycleState, publicIP, privateIP, ipv6, nil
			}
		}
	}
}

// TestConnection verifies OCI API credentials by fetching tenancy metadata and listing alive instances.
func (c *ociClient) TestConnection(ctx context.Context) (*TestConnectionResult, error) {
	if err := c.beforeCall(ctx, CategoryTest); err != nil {
		return nil, fmt.Errorf("get tenancy: %w", err)
	}
	tenancyResp, err := c.identity.GetTenancy(ctx, identity.GetTenancyRequest{
		TenancyId: common.String(c.cfg.TenancyOCID),
	})
	if err != nil {
		c.observeErr(err)
		return nil, fmt.Errorf("get tenancy: %w", err)
	}

	effectiveCompartment := c.cfg.EffectiveCompartment()
	instances, err := c.listAliveInstances(ctx, c.compute, c.network, effectiveCompartment, "", false, CategoryTest)
	if err != nil {
		return nil, fmt.Errorf("list instances: %w", err)
	}
	if len(instances) <= testConnectionMaxIPFetch {
		for i := range instances {
			pubIP, privIP, _ := c.lookupInstanceIPs(ctx, c.compute, c.network, effectiveCompartment, instances[i].ID, CategoryTest, false)
			instances[i].PublicIP = pubIP
			instances[i].PrivateIP = privIP
		}
	}

	return &TestConnectionResult{
		TenancyName: derefString(tenancyResp.Name),
		Region:      c.region,
		Instances:   instances,
	}, nil
}

// Discover queries availability domains, subnets, images, and alive instances for the given region and compartment,
// using cached results when available.
func (c *ociClient) Discover(ctx context.Context, region, shape, compartmentID string) (*DiscoverResult, error) {
	return c.DiscoverWithOptions(ctx, region, shape, compartmentID, false)
}

// DiscoverWithOptions queries availability domains, subnets, images, and alive instances for the given
// region and compartment, returning a cached result unless forceRefresh is true.
func (c *ociClient) DiscoverWithOptions(ctx context.Context, region, shape, compartmentID string, forceRefresh bool) (*DiscoverResult, error) {
	effectiveRegion := strings.TrimSpace(region)
	if effectiveRegion == "" {
		effectiveRegion = c.region
	}
	effectiveShape := strings.TrimSpace(shape)
	effectiveCompartment := strings.TrimSpace(compartmentID)
	if effectiveCompartment == "" {
		effectiveCompartment = c.cfg.EffectiveCompartment()
	}

	cacheKey := fmt.Sprintf("%s|%s|%s", effectiveRegion, effectiveShape, effectiveCompartment)
	if !forceRefresh && c.guard != nil {
		if cached, ok := c.guard.GetDiscoverCache(cacheKey); ok {
			return cached, nil
		}
	}

	effectiveRegion, computeClient, networkClient, identityClient, err := c.clientsForRegion(effectiveRegion)
	if err != nil {
		return nil, err
	}

	ads, err := c.listAvailabilityDomains(ctx, identityClient, effectiveCompartment, CategoryDiscover)
	if err != nil {
		return nil, fmt.Errorf("list availability domains: %w", err)
	}

	subnets, err := c.listSubnets(ctx, networkClient, effectiveCompartment, CategoryDiscover)
	if err != nil {
		return nil, fmt.Errorf("list subnets: %w", err)
	}

	images, err := c.listImages(ctx, computeClient, effectiveCompartment, effectiveShape, defaultMaxDiscoveredImages, CategoryDiscover)
	if err != nil {
		return nil, fmt.Errorf("list images: %w", err)
	}

	instances, err := c.listAliveInstances(ctx, computeClient, networkClient, effectiveCompartment, "", false, CategoryDiscover)
	if err != nil {
		return nil, fmt.Errorf("list instances: %w", err)
	}

	res := &DiscoverResult{
		Region:              effectiveRegion,
		AvailabilityDomains: ads,
		FaultDomains:        []string{"FAULT-DOMAIN-1", "FAULT-DOMAIN-2", "FAULT-DOMAIN-3"},
		Subnets:             subnets,
		Images:              images,
		Instances:           instances,
		FromCache:           false,
	}
	if c.guard != nil {
		c.guard.SetDiscoverCache(cacheKey, res)
	}
	return res, nil
}

// Preflight runs structured validation checks against OCI and the preset configuration before sniping.
func (c *ociClient) Preflight(ctx context.Context, preset config.Preset) (*PreflightResult, error) {
	checks := make([]PreflightCheck, 0, 6)
	effectiveCompartment := c.cfg.EffectiveCompartment()

	effectiveRegion, computeClient, networkClient, identityClient, clientErr := c.clientsForRegion(preset.EffectiveRegion(c.region))
	if clientErr != nil {
		checks = append(checks, PreflightCheck{
			Name:    "OCI 凭据与租户",
			Passed:  false,
			Message: FormatFriendlyError(clientErr),
		})
		return &PreflightResult{Passed: false, Checks: checks}, nil
	}

	// 1. OCI credentials & tenancy
	var tenancyResp identity.GetTenancyResponse
	err := c.beforeCall(ctx, CategoryPreflight)
	if err == nil {
		tenancyResp, err = identityClient.GetTenancy(ctx, identity.GetTenancyRequest{
			TenancyId: common.String(c.cfg.TenancyOCID),
		})
		if err != nil {
			c.observeErr(err)
		}
	}
	if err != nil {
		checks = append(checks, PreflightCheck{
			Name:    "OCI 凭据与租户",
			Passed:  false,
			Message: FormatFriendlyError(err),
		})
	} else {
		checks = append(checks, PreflightCheck{
			Name:    "OCI 凭据与租户",
			Passed:  true,
			Message: fmt.Sprintf("认证通过，租户「%s」（区域：%s）", derefString(tenancyResp.Name), effectiveRegion),
		})
	}

	// Dedicated 3-step preflight for in-place instance upgrade mode.
	if preset.IsUpgradeMode() {
		targetID := strings.TrimSpace(preset.TargetInstanceID)
		if targetID == "" {
			checks = append(checks, PreflightCheck{
				Name:    "目标实例检查",
				Passed:  false,
				Message: "尚未选择要原地升级的目标实例，请在预选配置中拉取并选择实例",
			})
		} else {
			var instResp core.GetInstanceResponse
			err := c.beforeCall(ctx, CategoryPreflight)
			if err == nil {
				instResp, err = computeClient.GetInstance(ctx, core.GetInstanceRequest{
					InstanceId: common.String(targetID),
				})
				if err != nil {
					c.observeErr(err)
				}
			}
			if err != nil {
				checks = append(checks, PreflightCheck{
					Name:    "目标实例检查",
					Passed:  false,
					Message: fmt.Sprintf("查询目标实例失败：%s", FormatFriendlyError(err)),
				})
			} else {
				inst := instResp.Instance
				state := inst.LifecycleState
				var curOCPU, curMem float32
				if inst.ShapeConfig != nil {
					if inst.ShapeConfig.Ocpus != nil {
						curOCPU = *inst.ShapeConfig.Ocpus
					}
					if inst.ShapeConfig.MemoryInGBs != nil {
						curMem = *inst.ShapeConfig.MemoryInGBs
					}
				}
				if state == core.InstanceLifecycleStateTerminated || state == core.InstanceLifecycleStateTerminating {
					checks = append(checks, PreflightCheck{
						Name:    "目标实例检查",
						Passed:  false,
						Message: fmt.Sprintf("目标实例「%s」当前状态为 %s，无法原地升级", derefString(inst.DisplayName), state),
					})
				} else {
					checks = append(checks, PreflightCheck{
						Name:    "目标实例检查",
						Passed:  true,
						Message: fmt.Sprintf("实例「%s」状态 %s，当前规格 %.0fC / %.0fG", derefString(inst.DisplayName), state, curOCPU, curMem),
					})
					if preset.OCPUs <= 0 || preset.MemoryInGBs <= 0 {
						checks = append(checks, PreflightCheck{
							Name:    "目标升配规格",
							Passed:  false,
							Message: "目标 OCPU 和内存必须大于 0",
						})
					} else if curOCPU >= preset.OCPUs && curMem >= preset.MemoryInGBs && strings.EqualFold(derefString(inst.Shape), strings.TrimSpace(preset.Shape)) {
						checks = append(checks, PreflightCheck{
							Name:    "目标升配规格",
							Passed:  false,
							Message: fmt.Sprintf("实例当前已是 %.0fC / %.0fG，已达到目标规格 %.0fC / %.0fG，无需升级", curOCPU, curMem, preset.OCPUs, preset.MemoryInGBs),
						})
					} else {
						checks = append(checks, PreflightCheck{
							Name:    "目标升配规格",
							Passed:  true,
							Message: fmt.Sprintf("将从 %.0fC / %.0fG 原地升级至 %.0fC / %.0fG（保留数据与 IP，成功时自动重启约 1~2 分钟）", curOCPU, curMem, preset.OCPUs, preset.MemoryInGBs),
						})
					}
				}
			}
		}

		allPassed := true
		for _, chk := range checks {
			if !chk.Passed {
				allPassed = false
				break
			}
		}
		return &PreflightResult{Passed: allPassed, Checks: checks}, nil
	}

	// 2. Region & Availability Domains
	ads, err := c.listAvailabilityDomains(ctx, identityClient, effectiveCompartment, CategoryPreflight)
	if err != nil {
		checks = append(checks, PreflightCheck{
			Name:    "区域与可用区",
			Passed:  false,
			Message: fmt.Sprintf("获取区域 %s 的可用区失败：%s", effectiveRegion, FormatFriendlyError(err)),
		})
	} else if len(preset.AvailabilityDomains) == 0 {
		checks = append(checks, PreflightCheck{
			Name:    "区域与可用区",
			Passed:  false,
			Message: fmt.Sprintf("尚未选择可用区（区域 %s 可选：%s）", effectiveRegion, strings.Join(ads, ", ")),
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
				Name:    "区域与可用区",
				Passed:  false,
				Message: fmt.Sprintf("以下可用区不属于区域 %s：%s", effectiveRegion, strings.Join(invalid, ", ")),
			})
		} else {
			checks = append(checks, PreflightCheck{
				Name:    "区域与可用区",
				Passed:  true,
				Message: fmt.Sprintf("区域 %s 下已校验 %d 个可用区", effectiveRegion, len(preset.AvailabilityDomains)),
			})
		}
	}

	// 3. Subnet exists
	if strings.TrimSpace(preset.SubnetID) == "" {
		checks = append(checks, PreflightCheck{
			Name:    "子网配置",
			Passed:  false,
			Message: "尚未选择子网，请在预选配置中拉取并选择子网",
		})
	} else {
		var subnetResp core.GetSubnetResponse
		err := c.beforeCall(ctx, CategoryPreflight)
		if err == nil {
			subnetResp, err = networkClient.GetSubnet(ctx, core.GetSubnetRequest{
				SubnetId: common.String(preset.SubnetID),
			})
			if err != nil {
				c.observeErr(err)
			}
		}
		if err != nil {
			checks = append(checks, PreflightCheck{
				Name:    "子网配置",
				Passed:  false,
				Message: fmt.Sprintf("查询子网失败：%s", FormatFriendlyError(err)),
			})
		} else if preset.AssignPublicIP && derefBool(subnetResp.ProhibitPublicIpOnVnic) {
			checks = append(checks, PreflightCheck{
				Name:    "子网配置",
				Passed:  false,
				Message: fmt.Sprintf("子网「%s」为私有子网（禁止公网 IPv4），但方案已开启自动分配公网 IPv4", derefString(subnetResp.DisplayName)),
			})
		} else if preset.AssignIPv6IP && derefString(subnetResp.Ipv6CidrBlock) == "" && len(subnetResp.Ipv6CidrBlocks) == 0 {
			checks = append(checks, PreflightCheck{
				Name:    "子网配置",
				Passed:  false,
				Message: "已开启自动分配 IPv6，但所选子网未配置 IPv6 CIDR 前缀，请先在甲骨文后台开启 IPv6 或关闭此开关",
			})
		} else {
			checks = append(checks, PreflightCheck{
				Name:    "子网配置",
				Passed:  true,
				Message: fmt.Sprintf("子网「%s」（%s）可用", derefString(subnetResp.DisplayName), derefString(subnetResp.CidrBlock)),
			})
		}
	}

	// 4. Image exists
	if strings.TrimSpace(preset.ImageID) == "" {
		checks = append(checks, PreflightCheck{
			Name:    "系统镜像",
			Passed:  false,
			Message: "尚未选择系统镜像，请在预选配置中拉取并选择镜像",
		})
	} else {
		var imageResp core.GetImageResponse
		err := c.beforeCall(ctx, CategoryPreflight)
		if err == nil {
			imageResp, err = computeClient.GetImage(ctx, core.GetImageRequest{
				ImageId: common.String(preset.ImageID),
			})
			if err != nil {
				c.observeErr(err)
			}
		}
		if err != nil {
			checks = append(checks, PreflightCheck{
				Name:    "系统镜像",
				Passed:  false,
				Message: fmt.Sprintf("查询系统镜像失败：%s", FormatFriendlyError(err)),
			})
		} else {
			checks = append(checks, PreflightCheck{
				Name:    "系统镜像",
				Passed:  true,
				Message: fmt.Sprintf("镜像「%s」（%s %s）可用", derefString(imageResp.DisplayName), derefString(imageResp.OperatingSystem), derefString(imageResp.OperatingSystemVersion)),
			})
		}
	}

	// 5. SSH public key syntax (if set)
	if err := validateSSHAuthorizedKeys(preset.SSHPublicKey); err != nil {
		checks = append(checks, PreflightCheck{
			Name:    "SSH 公钥",
			Passed:  false,
			Message: err.Error(),
		})
	} else if strings.TrimSpace(preset.SSHPublicKey) == "" {
		checks = append(checks, PreflightCheck{
			Name:    "SSH 公钥",
			Passed:  true,
			Message: "未配置 SSH 公钥（可选项）",
		})
	} else {
		checks = append(checks, PreflightCheck{
			Name:    "SSH 公钥",
			Passed:  true,
			Message: "SSH 公钥格式校验通过",
		})
	}

	// 6. Existing alive instance with preset.DisplayName
	if strings.TrimSpace(preset.DisplayName) == "" {
		checks = append(checks, PreflightCheck{
			Name:    "同名实例检查",
			Passed:  false,
			Message: "尚未填写实例名称",
		})
	} else {
		alive, err := c.listAliveInstances(ctx, computeClient, networkClient, effectiveCompartment, preset.DisplayName, false, CategoryPreflight)
		if err != nil {
			checks = append(checks, PreflightCheck{
				Name:    "同名实例检查",
				Passed:  false,
				Message: fmt.Sprintf("检查已有实例失败：%s", FormatFriendlyError(err)),
			})
		} else if len(alive) > 0 {
			checks = append(checks, PreflightCheck{
				Name:    "同名实例检查",
				Passed:  false,
				Message: fmt.Sprintf("当前区域已存在同名实例「%s」（状态：%s）", alive[0].DisplayName, alive[0].LifecycleState),
			})
		} else {
			checks = append(checks, PreflightCheck{
				Name:    "同名实例检查",
				Passed:  true,
				Message: fmt.Sprintf("当前区域尚无名为「%s」的存活实例", preset.DisplayName),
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
			return fmt.Errorf("第 %d 行 SSH 公钥格式无效，请检查是否完整复制", i+1)
		}
	}
	return nil
}

func (c *ociClient) listAvailabilityDomains(ctx context.Context, identityClient identity.IdentityClient, compartmentID, category string) ([]string, error) {
	if err := c.beforeCall(ctx, category); err != nil {
		return nil, err
	}
	resp, err := identityClient.ListAvailabilityDomains(ctx, identity.ListAvailabilityDomainsRequest{
		CompartmentId: common.String(compartmentID),
	})
	if err != nil {
		c.observeErr(err)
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

func (c *ociClient) listSubnets(ctx context.Context, networkClient core.VirtualNetworkClient, compartmentID, category string) ([]SubnetItem, error) {
	subnets := make([]SubnetItem, 0)
	var page *string

	for pageNum := 0; pageNum < maxPaginationPages; pageNum++ {
		if err := c.beforeCall(ctx, category); err != nil {
			return nil, err
		}
		resp, err := networkClient.ListSubnets(ctx, core.ListSubnetsRequest{
			CompartmentId: common.String(compartmentID),
			Page:          page,
		})
		if err != nil {
			c.observeErr(err)
			return nil, err
		}

		for _, s := range resp.Items {
			if s.LifecycleState == core.SubnetLifecycleStateTerminated || s.LifecycleState == core.SubnetLifecycleStateTerminating {
				continue
			}
			ipv6CIDR := strings.TrimSpace(derefString(s.Ipv6CidrBlock))
			if ipv6CIDR == "" && len(s.Ipv6CidrBlocks) > 0 {
				ipv6CIDR = strings.TrimSpace(s.Ipv6CidrBlocks[0])
			}
			subnets = append(subnets, SubnetItem{
				ID:               derefString(s.Id),
				DisplayName:      derefString(s.DisplayName),
				CIDRBlock:        derefString(s.CidrBlock),
				IPv6CIDRBlock:    ipv6CIDR,
				SupportsIPv6:     ipv6CIDR != "",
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

func (c *ociClient) listImages(ctx context.Context, computeClient core.ComputeClient, compartmentID, shape string, limit int, category string) ([]ImageItem, error) {
	type timedImage struct {
		item        ImageItem
		timeCreated time.Time
	}

	collected := make([]timedImage, 0)
	var page *string
	pageLimit := 100

	for pageNum := 0; pageNum < maxPaginationPages; pageNum++ {
		if err := c.beforeCall(ctx, category); err != nil {
			return nil, err
		}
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
			c.observeErr(err)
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
	for i, item := range collected {
		result[i] = item.item
	}
	return result, nil
}

func (c *ociClient) listAliveInstances(
	ctx context.Context,
	computeClient core.ComputeClient,
	networkClient core.VirtualNetworkClient,
	compartmentID, displayName string,
	withIPs bool,
	category string,
) ([]InstanceSummary, error) {
	instances := make([]InstanceSummary, 0)
	var page *string

	for pageNum := 0; pageNum < maxPaginationPages; pageNum++ {
		if err := c.beforeCall(ctx, category); err != nil {
			return nil, err
		}
		req := core.ListInstancesRequest{
			CompartmentId: common.String(compartmentID),
			Page:          page,
		}
		if strings.TrimSpace(displayName) != "" {
			req.DisplayName = common.String(displayName)
		}

		resp, err := computeClient.ListInstances(ctx, req)
		if err != nil {
			c.observeErr(err)
			return nil, err
		}

		for _, inst := range resp.Items {
			if inst.LifecycleState == core.InstanceLifecycleStateTerminated ||
				inst.LifecycleState == core.InstanceLifecycleStateTerminating {
				continue
			}

			instID := derefString(inst.Id)
			var pubIP, privIP string
			if withIPs {
				pubIP, privIP, _ = c.lookupInstanceIPs(ctx, computeClient, networkClient, compartmentID, instID, category, false)
			}

			var ocpus, memGB float32
			if inst.ShapeConfig != nil {
				if inst.ShapeConfig.Ocpus != nil {
					ocpus = *inst.ShapeConfig.Ocpus
				}
				if inst.ShapeConfig.MemoryInGBs != nil {
					memGB = *inst.ShapeConfig.MemoryInGBs
				}
			}

			instances = append(instances, InstanceSummary{
				ID:                 instID,
				DisplayName:        derefString(inst.DisplayName),
				LifecycleState:     string(inst.LifecycleState),
				Shape:              derefString(inst.Shape),
				OCPUs:              ocpus,
				MemoryInGBs:        memGB,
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

func (c *ociClient) lookupInstanceIPs(
	ctx context.Context,
	computeClient core.ComputeClient,
	networkClient core.VirtualNetworkClient,
	compartmentID, instanceID, category string,
	fetchIPv6 bool,
) (publicIP, privateIP, ipv6 string) {
	if instanceID == "" {
		return "", "", ""
	}
	if err := c.beforeCall(ctx, category); err != nil {
		return "", "", ""
	}
	attachResp, err := computeClient.ListVnicAttachments(ctx, core.ListVnicAttachmentsRequest{
		CompartmentId: common.String(compartmentID),
		InstanceId:    common.String(instanceID),
	})
	if err != nil {
		c.observeErr(err)
		return "", "", ""
	}

	var fallbackPub, fallbackPriv string
	var fallbackVnicID *string
	for _, att := range attachResp.Items {
		if att.VnicId == nil || *att.VnicId == "" {
			continue
		}
		if att.LifecycleState == core.VnicAttachmentLifecycleStateDetached ||
			att.LifecycleState == core.VnicAttachmentLifecycleStateDetaching {
			continue
		}

		if err := c.beforeCall(ctx, category); err != nil {
			break
		}
		vnicResp, err := networkClient.GetVnic(ctx, core.GetVnicRequest{
			VnicId: att.VnicId,
		})
		if err != nil {
			c.observeErr(err)
			continue
		}
		pub := derefString(vnicResp.PublicIp)
		priv := derefString(vnicResp.PrivateIp)
		if derefBool(vnicResp.IsPrimary) {
			var v6 string
			if fetchIPv6 {
				v6 = c.lookupVnicIPv6(ctx, networkClient, att.VnicId, category)
			}
			return pub, priv, v6
		}
		if fallbackPub == "" && fallbackPriv == "" && fallbackVnicID == nil {
			fallbackPub, fallbackPriv = pub, priv
			fallbackVnicID = att.VnicId
		}
	}

	var fallbackV6 string
	if fetchIPv6 && fallbackVnicID != nil {
		fallbackV6 = c.lookupVnicIPv6(ctx, networkClient, fallbackVnicID, category)
	}
	return fallbackPub, fallbackPriv, fallbackV6
}

func (c *ociClient) lookupVnicIPv6(
	ctx context.Context,
	networkClient core.VirtualNetworkClient,
	vnicID *string,
	category string,
) string {
	if vnicID == nil || *vnicID == "" {
		return ""
	}
	if err := c.beforeCall(ctx, category); err != nil {
		return ""
	}
	resp, err := networkClient.ListIpv6s(ctx, core.ListIpv6sRequest{
		VnicId: vnicID,
	})
	if err != nil {
		c.observeErr(err)
		return ""
	}
	for _, item := range resp.Items {
		if addr := strings.TrimSpace(derefString(item.IpAddress)); addr != "" {
			return addr
		}
	}
	return ""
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
