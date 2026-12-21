package oci

import (
	"fmt"
	"strings"
)

// ParsedConfig holds the core fields parsed from a raw OCI ~/.oci/config snippet.
type ParsedConfig struct {
	UserOCID    string `json:"user_ocid"`
	Fingerprint string `json:"fingerprint"`
	TenancyOCID string `json:"tenancy_ocid"`
	Region      string `json:"region"`
}

// ParseRawConfig parses an OCI INI-style configuration snippet.
// It prefers the [DEFAULT] section when present, falling back to the first profile
// (or top-level key=value lines if no section header is provided).
func ParseRawConfig(raw string) (*ParsedConfig, error) {
	type section struct {
		name   string
		values map[string]string
	}

	var sections []*section
	sectionIndex := make(map[string]*section)

	getOrCreate := func(name string) *section {
		if s, ok := sectionIndex[name]; ok {
			return s
		}
		s := &section{
			name:   name,
			values: make(map[string]string),
		}
		sections = append(sections, s)
		sectionIndex[name] = s
		return s
	}

	var current *section
	lines := strings.Split(raw, "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}

		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			name := strings.TrimSpace(line[1 : len(line)-1])
			current = getOrCreate(name)
			continue
		}

		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}

		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.TrimSpace(val)
		if key == "" {
			continue
		}

		if current == nil {
			current = getOrCreate("")
		}
		current.values[key] = val
	}

	if len(sections) == 0 {
		return nil, fmt.Errorf("empty OCI config")
	}

	// Prefer [DEFAULT] (exact or case-insensitive); otherwise pick the first profile.
	var chosen *section
	for _, s := range sections {
		if s.name == "DEFAULT" {
			chosen = s
			break
		}
	}
	if chosen == nil {
		for _, s := range sections {
			if strings.EqualFold(s.name, "DEFAULT") {
				chosen = s
				break
			}
		}
	}
	if chosen == nil {
		chosen = sections[0]
	}

	cfg := &ParsedConfig{
		UserOCID:    chosen.values["user"],
		Fingerprint: chosen.values["fingerprint"],
		TenancyOCID: chosen.values["tenancy"],
		Region:      chosen.values["region"],
	}

	var missing []string
	if cfg.UserOCID == "" {
		missing = append(missing, "user")
	}
	if cfg.Fingerprint == "" {
		missing = append(missing, "fingerprint")
	}
	if cfg.TenancyOCID == "" {
		missing = append(missing, "tenancy")
	}
	if cfg.Region == "" {
		missing = append(missing, "region")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing required OCI config fields: %s", strings.Join(missing, ", "))
	}

	return cfg, nil
}
