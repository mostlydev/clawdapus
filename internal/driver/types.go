package driver

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/mostlydev/clawdapus/internal/engine"
	"github.com/mostlydev/clawdapus/internal/schedule"
)

// Driver translates Clawfile intent into runner-specific enforcement.
// Fail-closed: Validate runs before compose up, PostApply runs after.
type Driver interface {
	Validate(rc *ResolvedClaw) error
	Materialize(rc *ResolvedClaw, opts MaterializeOpts) (*MaterializeResult, error)
	PostApply(rc *ResolvedClaw, opts PostApplyOpts) error
	HealthProbe(ref ContainerRef) (*Health, error)
}

// BaseImageProvider is optionally implemented by drivers that can auto-build
// their base image when it's not available locally.
type BaseImageProvider interface {
	BaseImage() (tag string, dockerfile string)
}

// RunnerBaseProvider is optionally implemented by drivers whose base image is
// a synthetic local alias refreshed from upstream sources.
type RunnerBaseProvider interface {
	BaseImageProvider
	RunnerAlias() string
}

// RunnerVersionProber is optionally implemented by RunnerBaseProvider drivers
// that can report the installed upstream runner version.
type RunnerVersionProber interface {
	RunnerVersionProbe() []string
}

// DirectTurnWaker opts a runner into compiler-owned scheduling and bounded
// direct turns, independently of the lifecycle Driver interface.
type DirectTurnWaker interface {
	WakeHelper() string
	InvocationTimeoutSeconds(*ResolvedClaw) (int, error)
}

// Invocation is a scheduled agent task resolved from image labels or pod x-claw.invoke.
type Invocation struct {
	ID       string           `json:"id,omitempty"`
	Schedule string           // 5-field cron expression (e.g., "15 8 * * 1-5")
	Message  string           // agent task payload (agentTurn message)
	Channel  string           `json:"channel,omitempty"` // resolved delivery platform
	To       string           // platform delivery target (channel/chat ID; empty = driver default behavior)
	Name     string           // human-readable job name (optional, derived from message if empty)
	Origin   InvocationOrigin `json:"origin,omitempty"`
	When     *schedule.When   `json:"when,omitempty"`
}

type InvocationOrigin string

const (
	OriginImage InvocationOrigin = "image"
	OriginPod   InvocationOrigin = "pod"
)

func DeterministicInvocationID(serviceName string, origin InvocationOrigin, scheduleExpr, message string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		strings.TrimSpace(serviceName),
		string(origin),
		strings.TrimSpace(scheduleExpr),
		strings.TrimSpace(message),
	}, "|")))
	return hex.EncodeToString(sum[:6])
}

// ResolvedClaw combines image-level claw labels with pod-level x-claw overrides.
type ResolvedClaw struct {
	ServiceName     string
	ImageRef        string
	ClawType        string
	Agent           string            // filename from image labels (e.g., "AGENTS.md")
	AgentHostPath   string            // resolved host path for bind mount
	Persona         string            // runtime persona ref from x-claw or image metadata
	PersonaHostPath string            // resolved host path for persona workspace mount
	Models          map[string]string // slot -> provider/model
	// RequestedModels holds, for each slot that named a model family, the
	// reference the pod wrote ("openai/@terra"). Models holds what it
	// resolved to. Slots that named an exact model are absent.
	RequestedModels map[string]string
	ReasoningEffort map[string]string                 // slot -> per-run reasoning effort (x-claw.reasoning-effort)
	Handles         map[string]*HandleInfo            // platform -> contact card (from x-claw handles block)
	PeerHandles     map[string]map[string]*HandleInfo // service name -> platform -> HandleInfo for sibling services
	Includes        []ResolvedInclude                 // composed contract fragments from x-claw.include
	Feeds           []ResolvedFeed
	Surfaces        []ResolvedSurface
	Skills          []ResolvedSkill
	Privileges      map[string]string
	Configures      []string          // openclaw config set commands from labels
	Invocations     []Invocation      // scheduled agent tasks from image labels + pod x-claw.invoke
	Count           int               // from pod x-claw (default 1)
	Environment     map[string]string // from pod environment block
	RuntimeEnv      map[string]string // compose interpolation context: pod .env plus process env
	Timezone        string            // resolved service timezone from TZ env (falls back to UTC)
	Cllama          []string          // ordered cllama proxy types (e.g., ["passthrough"])
	CllamaToken     string            // per-agent bearer token injected when cllama is active
	Hermes          *HermesConfig     // Hermes-specific pod config

	// ProviderPreferences maps an openrouter/* model slot to the OpenRouter
	// routing preferences a per-run worker sends (x-claw.provider-preferences).
	ProviderPreferences map[string]*OpenRouterPreferences
}

type HermesConfig struct {
	AllowTools   []string
	DisableTools []string
	AllowSilent  bool
}

// HandleInfo is the full contact card for an agent on a platform.
// Enables sibling services to mention, message, and route to this agent.
type HandleInfo struct {
	ID       string      `json:"id"`
	Username string      `json:"username,omitempty"`
	Guilds   []GuildInfo `json:"guilds,omitempty"`
}

// GuildInfo describes one guild/server/workspace membership.
type GuildInfo struct {
	ID       string        `json:"id"`
	Name     string        `json:"name,omitempty"`
	Channels []ChannelInfo `json:"channels,omitempty"`
}

// ChannelInfo describes a single channel within a guild.
type ChannelInfo struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

type ResolvedSkill struct {
	Name     string // basename (e.g., "custom-workflow.md")
	HostPath string // resolved absolute host path
}

type ResolvedInclude struct {
	ID          string
	Mode        string
	Description string
	HostPath    string
	SkillName   string // set for reference includes mounted into the skill directory
}

// ChannelGuildConfig is the routing config for one guild in a channel surface.
type ChannelGuildConfig struct {
	Policy         string   // "allowlist", "denylist", or "" (inherit platform default)
	Users          []string // user IDs for the policy list
	RequireMention bool
}

// ChannelDMConfig is the DM routing config for a channel surface.
type ChannelDMConfig struct {
	Enabled   bool
	Policy    string   // "pairing", "allowlist", "open", "disabled", or "" (legacy "denylist" alias supported)
	AllowFrom []string // user IDs allowed to DM the bot
}

// ChannelConfig is the full routing config declared in a map-form channel surface.
// Non-nil only when the pod declares map form (channel://discord: {...}).
type ChannelConfig struct {
	Guilds            map[string]ChannelGuildConfig // guild ID → routing config
	DM                ChannelDMConfig
	AllowFromHandles  bool     // append all declared platform handles to each guild users[] allowlist
	AllowFromServices []string // append Discord bot IDs derived from these pod service envs
}

type ResolvedSurface struct {
	Scheme        string              // channel, service, volume, host, egress
	Target        string              // discord, fleet-master, shared-cache, etc.
	AccessMode    string              // read-only, read-write (for volume/host surfaces)
	Ports         []string            // exposed ports from service definition (service surfaces only)
	SkillName     string              // mounted skill filename for this surface when one exists
	ServiceInfo   *ServiceSurfaceInfo // non-nil when a service surface has descriptor metadata
	ChannelConfig *ChannelConfig      // non-nil only for map-form channel surfaces
}

type ResolvedFeed struct {
	Name        string
	Source      string
	Path        string
	TTL         int
	Description string
}

type ServiceSurfaceInfo struct {
	Description string
	AuthType    string
	AuthEnv     string
	Endpoints   []ServiceEndpoint
}

type ServiceEndpoint struct {
	Method      string
	Path        string
	Description string
}

type GeneratedSkill struct {
	Name    string // filename (e.g., "surface-fleet-master.md")
	Content []byte // skill file content
}

type MaterializeOpts struct {
	RuntimeDir string // host directory for generated artifacts
	StateDir   string // host directory for durable writable state
	PodName    string // pod name for context injection (CLAWDAPUS.md)
}

// MaterializeResult describes what the compose generator must add to the service.
type MaterializeResult struct {
	Mounts          []Mount
	Tmpfs           []string          // paths needing tmpfs (for read_only: true)
	Environment     map[string]string // additional env vars
	User            string            // optional compose user override (lower priority than explicit compose user)
	Healthcheck     *Healthcheck
	ReadOnly        bool   // default: true
	Restart         string // default: "on-failure"
	StopGracePeriod string // optional driver default; explicit compose value wins
	SkillDir        string // container path for skills (e.g., "/claw/skills")
	SkillLayout     string // "" (flat, default) or "directory" (Claude Code: skills/name/SKILL.md)
}

type Mount struct {
	HostPath          string
	HostPathByService map[string]string // optional host path override keyed by emitted compose service name
	ContainerPath     string
	ReadOnly          bool
}

type Healthcheck struct {
	StartPeriod string
	Test        []string
	Interval    string
	Timeout     string
	Retries     int
}

type PostApplyOpts struct {
	ContainerID string
	Runtime     engine.ContainerOpener
}

type ContainerRef struct {
	ContainerID string
	ServiceName string
	Runtime     engine.ContainerOpener
}

type Health struct {
	OK     bool
	Detail string
}

// OpenRouterPreferences is the validated subset of OpenRouter's provider
// routing object. Every field may only narrow routing: the booleans accept a
// single value and data collection can only be denied.
type OpenRouterPreferences struct {
	Only              []string
	ZDR               *bool  // true only
	AllowFallbacks    *bool  // false only
	RequireParameters *bool  // true only
	DataCollection    string // "deny" only
}

// Object returns the OpenRouter "provider" request object.
func (p *OpenRouterPreferences) Object() map[string]interface{} {
	out := map[string]interface{}{}
	if len(p.Only) > 0 {
		only := make([]interface{}, len(p.Only))
		for i, slug := range p.Only {
			only[i] = slug
		}
		out["only"] = only
	}
	if p.ZDR != nil {
		out["zdr"] = *p.ZDR
	}
	if p.AllowFallbacks != nil {
		out["allow_fallbacks"] = *p.AllowFallbacks
	}
	if p.RequireParameters != nil {
		out["require_parameters"] = *p.RequireParameters
	}
	if p.DataCollection != "" {
		out["data_collection"] = p.DataCollection
	}
	return out
}
