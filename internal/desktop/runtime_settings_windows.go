package desktop

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/detection"
	"relayloom/internal/infrastructure/kernel"
	"relayloom/internal/infrastructure/sqlite"
	"relayloom/locales"
)

const (
	defaultKernelAdapter = "singbox"

	// defaultTestURL is the built-in latency-test target used when nothing else
	// is configured.
	defaultTestURL       = "https://www.gstatic.com/generate_204"
	defaultCloseBehavior = "tray"
	defaultEndpointID    = "default"
	// legacyTestTargetID carries a TestURL saved before selectable targets
	// existed so it survives the migration instead of being dropped.
	legacyTestTargetID = "custom-legacy"
)

// DetectionTarget is one selectable latency-test address.
type DetectionTarget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

func defaultDetectionTargets() []DetectionTarget {
	return []DetectionTarget{
		{ID: "google", Name: "Google", URL: "https://www.gstatic.com/generate_204"},
		{ID: "cloudflare", Name: "Cloudflare", URL: "https://cp.cloudflare.com/generate_204"},
		{ID: "apple", Name: "Apple", URL: "https://www.apple.com/library/test/success.html"},
	}
}

func cloneDetectionTargets(values []DetectionTarget) []DetectionTarget {
	return append([]DetectionTarget(nil), values...)
}

type TrustedKernel struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

func settingsView(s sqlite.Settings, r runtimeSettings) WorkspaceSettings {
	refresh := s.RefreshMinutes
	if r.AutoRefreshDisabled {
		refresh = 0
	}
	behavior := r.CloseBehavior
	if behavior != "quit" {
		behavior = defaultCloseBehavior
	}
	language := r.language()
	return WorkspaceSettings{
		RefreshMinutes: refresh, SubscriptionPort: s.SubscriptionPort, Revision: strconv.FormatInt(s.Revision, 10),
		DetectionURL: r.testURL(), CloseBehavior: behavior,
		DetectionTargets: r.targets(), ActiveDetectionTargetID: r.activeTargetID(),
		ActiveKernelAdapter: r.activeKernelAdapter(),
		Language:            language, EffectiveLanguage: locales.Resolve(language),
		Geo: r.geoSettings(),
	}
}

type runtimeSettings struct {
	// SingBox is decoded from older workspaces only. A user-selected external
	// kernel is deliberately ignored: detection always uses the bundled,
	// digest-pinned component discovered at startup.
	SingBox kernel.BinaryConfig
	// Endpoints and DefaultEndpointID are decoded from older workspaces only.
	// They are no longer editable; testURL falls back to the old default
	// endpoint's TCP URL when no single TestURL has been saved.
	Endpoints           []detection.Endpoint
	DefaultEndpointID   string
	TestURL             string            `json:"testUrl,omitempty"`
	TestTargets         []DetectionTarget `json:"testTargets,omitempty"`
	ActiveTestTargetID  string            `json:"activeTestTargetId,omitempty"`
	AutoRefreshDisabled bool              `json:"autoRefreshDisabled,omitempty"`
	CloseBehavior       string            `json:"closeBehavior,omitempty"`
	// Language stores the preference ("auto" or a concrete locale). Workspaces
	// saved before the setting existed default to following the system.
	Language            string                   `json:"language,omitempty"`
	Geo                 *generation.GeoSettings  `json:"geo,omitempty"`
	ActiveKernelAdapter string                   `json:"activeKernelAdapter,omitempty"`
	TrustedKernels      map[string]TrustedKernel `json:"trustedKernels,omitempty"`
}

func (r runtimeSettings) activeKernelAdapter() string {
	switch r.ActiveKernelAdapter {
	case "singbox", "mihomo", "xray":
		return r.ActiveKernelAdapter
	default:
		return defaultKernelAdapter
	}
}

func (r runtimeSettings) resolveKernel(dataDir string) (string, kernel.BinaryConfig) {
	adapterID := r.activeKernelAdapter()
	if strings.TrimSpace(dataDir) == "" {
		return adapterID, kernel.BinaryConfig{AdapterID: adapterID}
	}
	mgr := kernel.NewManager(dataDir)
	trusted := r.TrustedKernels[adapterID]
	cfg, _, err := mgr.ResolveBinary(adapterID, trusted.Version, trusted.SHA256)
	if err != nil {
		return adapterID, kernel.BinaryConfig{AdapterID: adapterID}
	}
	return adapterID, cfg
}

// language returns the stored preference, defaulting to "auto".
func (r runtimeSettings) language() string {
	if locales.ValidLanguage(r.Language) {
		return r.Language
	}
	return locales.Auto
}

func (r runtimeSettings) geoSettings() generation.GeoSettings {
	if r.Geo != nil {
		return r.Geo.Normalized()
	}
	return generation.DefaultGeoSettings()
}

func loadRuntimeSettings(ctx context.Context, workspace *sqlite.Workspace) (runtimeSettings, error) {
	var value runtimeSettings
	data, err := workspace.RuntimeSettings(ctx)
	if err != nil || len(data) == 0 {
		return value, err
	}
	defer clear(data)
	err = json.Unmarshal(data, &value)
	return value, err
}

func (r runtimeSettings) validator(dataDir string) (string, *kernel.Validator) {
	adapterID, cfg := r.resolveKernel(dataDir)
	return adapterID, kernel.NewValidator(kernel.KernelConfig{SingBox: cfg})
}

// legacyURL is the address an older workspace saved before selectable targets
// existed.
func (r runtimeSettings) legacyURL() string {
	if raw := strings.TrimSpace(r.TestURL); raw != "" {
		return raw
	}
	if r.DefaultEndpointID != "" && r.DefaultEndpointID != defaultEndpointID {
		for _, endpoint := range r.Endpoints {
			if endpoint.ID == r.DefaultEndpointID && detection.ValidTCPURL(endpoint.TCPURL) {
				return endpoint.TCPURL
			}
		}
	}
	return defaultTestURL
}

// targets returns the effective list. A workspace that only saved the legacy
// single URL keeps it as an extra "自定义" entry so nothing is lost.
func (r runtimeSettings) targets() []DetectionTarget {
	if len(r.TestTargets) > 0 {
		return cloneDetectionTargets(r.TestTargets)
	}
	list := defaultDetectionTargets()
	raw := r.legacyURL()
	for _, target := range list {
		if target.URL == raw {
			return list
		}
	}
	return append(list, DetectionTarget{ID: legacyTestTargetID, Name: locales.T("settings.detection.customTarget", nil), URL: raw})
}

func (r runtimeSettings) activeTargetID() string {
	targets := r.targets()
	for _, target := range targets {
		if target.ID == r.ActiveTestTargetID {
			return target.ID
		}
	}
	raw := r.legacyURL()
	for _, target := range targets {
		if target.URL == raw {
			return target.ID
		}
	}
	return targets[0].ID
}

func (r runtimeSettings) activeTarget() DetectionTarget {
	targets := r.targets()
	id := r.activeTargetID()
	for _, target := range targets {
		if target.ID == id {
			return target
		}
	}
	return targets[0]
}

// testURL resolves the active target, including the legacy migration path.
func (r runtimeSettings) testURL() string {
	return r.activeTarget().URL
}

// detectionEndpoint builds the one effective endpoint for a probe task. The ID
// stays "default" so persisted results and task inputs remain compatible.
func (r runtimeSettings) detectionEndpoint() detection.Endpoint {
	target := r.activeTarget()
	return detection.Endpoint{ID: defaultEndpointID, Name: target.Name, TCPURL: target.URL}
}

// setLegacyTestURL keeps the single-URL update path compatible with the target
// list: the URL becomes the active target, or a "自定义" entry when unknown.
func (r *runtimeSettings) setLegacyTestURL(raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = defaultTestURL
	}
	r.TestURL = raw
	if len(r.TestTargets) == 0 {
		return
	}
	for _, target := range r.TestTargets {
		if target.URL == raw {
			r.ActiveTestTargetID = target.ID
			return
		}
	}
	for i, target := range r.TestTargets {
		if target.ID == legacyTestTargetID {
			r.TestTargets[i].URL = raw
			r.TestTargets[i].Name = locales.T("settings.detection.customTarget", nil)
			r.ActiveTestTargetID = legacyTestTargetID
			return
		}
	}
	r.TestTargets = append(r.TestTargets, DetectionTarget{ID: legacyTestTargetID, Name: locales.T("settings.detection.customTarget", nil), URL: raw})
	r.ActiveTestTargetID = legacyTestTargetID
}

func hasDetectionTarget(targets []DetectionTarget, id string) bool {
	for _, target := range targets {
		if target.ID == id {
			return true
		}
	}
	return false
}

// normalizeDetectionTargets validates and canonicalizes the editable list so
// the stored form never contains blank names, non-HTTPS URLs or duplicate IDs.
func normalizeDetectionTargets(input []DetectionTarget) ([]DetectionTarget, string) {
	if len(input) < 1 || len(input) > 32 {
		return nil, "err.settings.detection.targetCount"
	}
	list := make([]DetectionTarget, 0, len(input))
	seen := make(map[string]bool, len(input))
	for _, item := range input {
		name := strings.TrimSpace(item.Name)
		if name == "" || utf8.RuneCountInString(name) > 48 {
			return nil, "err.settings.detection.targetName"
		}
		raw := strings.TrimSpace(item.URL)
		if !detection.ValidTCPURL(raw) {
			return nil, "err.settings.detection.targetUrl"
		}
		id := strings.TrimSpace(item.ID)
		if id == "" {
			id = "target-" + uuid.NewString()
		}
		if seen[id] {
			return nil, "err.settings.detection.targetDuplicate"
		}
		seen[id] = true
		list = append(list, DetectionTarget{ID: id, Name: name, URL: raw})
	}
	return list, ""
}

// setTargets stores a validated list and its active target, mirroring the
// chosen URL into TestURL so older read paths stay correct.
func (r *runtimeSettings) setTargets(targets []DetectionTarget, activeID string) {
	r.TestTargets = cloneDetectionTargets(targets)
	r.ActiveTestTargetID = activeID
	for _, target := range r.TestTargets {
		if target.ID == activeID {
			r.TestURL = target.URL
			return
		}
	}
	if len(r.TestTargets) > 0 {
		r.TestURL = r.TestTargets[0].URL
	}
}
