package api

import (
	"context"
	"errors"
	"time"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/notify"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/oci"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/sniper"
)

// OCIFactory creates concrete OCI clients. Exposed as a field on Server for testability.
type OCIFactory func(cfg config.OCIConfig, regionOverride string) (oci.Client, error)

type ociCloudAdapter struct {
	client oci.Client
	region string
}

// NewSniperCloudFactory adapts an OCIFactory into a sniper.CloudClientFactory.
func NewSniperCloudFactory(factory OCIFactory) sniper.CloudClientFactory {
	if factory == nil {
		factory = oci.NewClient
	}
	return func(cfg config.OCIConfig, regionOverride string) (sniper.CloudClient, error) {
		region := regionOverride
		if region == "" {
			region = cfg.Region
		}
		c, err := factory(cfg, regionOverride)
		if err != nil {
			return nil, err
		}
		return &ociCloudAdapter{client: c, region: region}, nil
	}
}

func (a *ociCloudAdapter) FindAliveInstance(ctx context.Context, compartmentID, displayName string) (*config.SniperResult, error) {
	inst, err := a.client.FindAliveInstance(ctx, compartmentID, displayName)
	if err != nil {
		return nil, toAttemptError(err)
	}
	if inst == nil {
		return nil, nil
	}
	return &config.SniperResult{
		InstanceID:         inst.ID,
		DisplayName:        inst.DisplayName,
		LifecycleState:     inst.LifecycleState,
		Region:             a.region,
		AvailabilityDomain: inst.AvailabilityDomain,
		Shape:              inst.Shape,
		OCPUs:              inst.OCPUs,
		MemoryInGBs:        inst.MemoryInGBs,
		PublicIP:           inst.PublicIP,
		PrivateIP:          inst.PrivateIP,
		IPv6Address:        inst.IPv6Address,
	}, nil
}

func (a *ociCloudAdapter) GetInstanceSummary(ctx context.Context, instanceID string) (*config.SniperResult, error) {
	inst, err := a.client.GetInstanceSummary(ctx, instanceID)
	if err != nil {
		return nil, toAttemptError(err)
	}
	if inst == nil {
		return nil, nil
	}
	return &config.SniperResult{
		InstanceID:         inst.ID,
		DisplayName:        inst.DisplayName,
		LifecycleState:     inst.LifecycleState,
		Region:             a.region,
		AvailabilityDomain: inst.AvailabilityDomain,
		Shape:              inst.Shape,
		OCPUs:              inst.OCPUs,
		MemoryInGBs:        inst.MemoryInGBs,
		PublicIP:           inst.PublicIP,
		PrivateIP:          inst.PrivateIP,
		IPv6Address:        inst.IPv6Address,
	}, nil
}

func (a *ociCloudAdapter) LaunchInstance(ctx context.Context, preset config.Preset, ad string) (*config.SniperResult, error) {
	res, err := a.client.LaunchInstance(ctx, preset, ad)
	if err != nil {
		return nil, toAttemptError(err)
	}
	return res, nil
}

func (a *ociCloudAdapter) UpgradeInstance(ctx context.Context, preset config.Preset) (*config.SniperResult, error) {
	res, err := a.client.UpgradeInstance(ctx, preset)
	if err != nil {
		return nil, toAttemptError(err)
	}
	return res, nil
}

func (a *ociCloudAdapter) WaitForInstanceIP(ctx context.Context, instanceID string, timeout time.Duration) (string, string, string, string, error) {
	return a.client.WaitForInstanceIP(ctx, instanceID, timeout)
}

func toAttemptError(err error) error {
	if err == nil {
		return nil
	}
	var le *oci.LaunchError
	if !errors.As(err, &le) {
		le = oci.ClassifyLaunchError(err)
	}
	if le == nil {
		return err
	}
	return &sniper.AttemptError{
		Kind:         sniper.ErrorKind(le.Kind),
		StatusCode:   le.StatusCode,
		Code:         le.Code,
		Message:      le.Message,
		OpcRequestID: le.OpcRequestID,
		RetryAfter:   le.RetryAfter,
		Err:          le.Err,
	}
}

type sniperNotifierAdapter struct {
	notifier notify.Notifier
	logs     *sniper.LogHub
}

// NewSniperNotifierAdapter adapts notify.Notifier to sniper.Notifier and logs delivery status.
func NewSniperNotifierAdapter(n notify.Notifier, logs *sniper.LogHub) sniper.Notifier {
	return &sniperNotifierAdapter{notifier: n, logs: logs}
}

func (a *sniperNotifierAdapter) Send(ctx context.Context, cfg config.NotifyConfig, msg sniper.NotifyMessage) {
	if a.notifier == nil {
		return
	}
	results := a.notifier.Send(ctx, cfg, notify.Message{
		Event:  notify.EventType(msg.Event),
		Title:  msg.Title,
		Body:   msg.Body,
		Fields: msg.Fields,
	})
	if a.logs == nil {
		return
	}
	for _, r := range results {
		if !r.Enabled {
			continue
		}
		if r.Success {
			a.logs.Info("通知已发送 [%s] (%dms)", r.Channel, r.LatencyMs)
		} else {
			a.logs.Warn("通知发送失败 [%s]: %s", r.Channel, r.Error)
		}
	}
}
