// Package internal contains all shared components across the application.
package internal

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/impactscope-organization/wobsongo/internal/model"
	"github.com/impactscope-organization/wobsongo/internal/queue"
	"github.com/joho/godotenv"
)

const (
	DevelopmentEnv = "development"
	TestingEnv     = "testing"
	StagingEnv     = "staging"
	ProductionEnv  = "production"

	// envTrue is the canonical string value for boolean "true" env vars.
	envTrue     = "true"
	schemeHTTPS = "https"
)

// StorageProvider defines the supported storage backends.
type StorageProvider string

const (
	// MockStorageProvider is the mock storage provider for testing.
	MockStorageProvider StorageProvider = "mock"

	// LocalFSProvider is the local filesystem storage provider.
	LocalFSProvider StorageProvider = "local"

	// S3Provider is the S3-compatible storage provider.
	S3Provider StorageProvider = "s3"
)

// S3Config holds the configuration for S3-compatible storage.
type S3Config struct {
	Endpoint   string `json:"endpoint"` // "localhost:9000" or "nyc3.digitaloceanspaces.com"
	Region     string `json:"region"`   // "us-east-1" or "nyc3"
	AccessKey  string `json:"-"`        // Never included in JSON (security)
	SecretKey  string `json:"-"`        // Never included in JSON (security)
	BucketName string `json:"bucket_name"`
	UseSSL     bool   `json:"use_ssl"`
}

// VLMConfig holds the configuration for the image-captioning VLM endpoint —
// a generic OpenAI-compatible vision chat-completions API (works against
// self-hosted vLLM/Ollama or any hosted open-weight-model provider using
// that shape).
type VLMConfig struct {
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	APIKey  string `json:"-"` // Never included in JSON (security); optional — self-hosted servers often need no auth
}

// EmbeddingConfig holds the configuration for the chunk-embedding endpoint —
// a generic OpenAI-compatible embeddings API (works against self-hosted
// vLLM/text-embeddings-inference or any hosted provider using that shape).
type EmbeddingConfig struct {
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	APIKey  string `json:"-"` // Never included in JSON (security); optional — self-hosted servers often need no auth

	// Provider selects which wire shape to speak. "openai" (default) is the
	// generic OpenAI-compatible /v1/embeddings shape (external.EmbeddingClient).
	// "modal-bge" is a custom shape used by some bespoke Modal deployments
	// (see external.ModalBGEClient) — a single POST to BaseURL itself with
	// {"texts": [...]}, not /v1/embeddings with {"model", "input"}.
	Provider string `json:"provider"`
}

// EmbeddingProviderOpenAI and EmbeddingProviderModalBGE are the recognized
// values for EmbeddingConfig.Provider.
const (
	EmbeddingProviderOpenAI   = "openai"
	EmbeddingProviderModalBGE = "modal-bge"
)

// ExtractionConfig holds the configuration for the atomic-knowledge
// extraction endpoint — a generic OpenAI-compatible text chat-completions
// API (works against self-hosted vLLM/Ollama or any hosted provider using
// that shape). Decoupled from VLMConfig: captioning needs vision, extraction
// is text-only reasoning, and each may warrant a different model.
type ExtractionConfig struct {
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	APIKey  string `json:"-"` // Never included in JSON (security); optional — self-hosted servers often need no auth
	// Concurrency bounds how many chunks ExtractKnowledgeWorker extracts at
	// once. There's no documented rate limit to size this against precisely
	// for a given provider — defaults to a conservative 5 and is tunable via
	// EXTRACTION_CONCURRENCY without a code change/redeploy, since the right
	// number depends on the specific endpoint's actual tolerance.
	Concurrency int `json:"concurrency"`
}

// TranslationConfig holds the configuration for the chunk/fact translation
// endpoint — a generic OpenAI-compatible text chat-completions API. Decoupled
// from ExtractionConfig so it can point at a cheaper dedicated MT backend
// later, though it defaults to the same endpoint as extraction in practice.
type TranslationConfig struct {
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	APIKey  string `json:"-"` // Never included in JSON (security); optional — self-hosted servers often need no auth
	// Concurrency bounds how many chunks TranslateChunksWorker translates at
	// once, mirroring ExtractionConfig.Concurrency's reasoning exactly.
	Concurrency int `json:"concurrency"`
}

// ClaimCheckConfig holds the configuration for the claim-checking endpoints
// (scope/decomposition analysis and verdict judging) — both generic
// OpenAI-compatible text chat-completions APIs, expected to point at the
// same backend as ExtractionConfig in practice, but decoupled as its own
// config since the claim-checking feature is logically separate from
// document ingestion.
type ClaimCheckConfig struct {
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	APIKey  string `json:"-"` // Never included in JSON (security); optional — self-hosted servers often need no auth
}

// EmailConfig groups transactional email configurations.
type EmailConfig struct {
	// Transactional holds configuration for user-triggered emails.
	Transactional TransactionalEmailConfig
}

// TransactionalEmailConfig holds configuration for user-triggered emails
// such as password reset, email verification, etc.
type TransactionalEmailConfig struct {
	// Provider is the email delivery backend to use for transactional emails.
	Provider Provider

	// FromName is the display name for the sender.
	FromName string

	// FromAddress is the email address for the sender.
	FromAddress string

	// SMTPHost is the SMTP server host for sending emails.
	SMTPHost string

	// SMTPPort is the SMTP server port for sending emails.
	SMTPPort int

	// SMTPUsername is the username for SMTP authentication.
	SMTPUsername string

	// SMTPPassword is the password for SMTP authentication.
	SMTPPassword string
}

// ApifyConfig holds the configuration for Apify API and its actors.
type ApifyConfig struct {
	// Token is the API token used to authenticate with the Apify API.
	Token string `json:"-"`

	// TikTokActorID is the Apify Actor ID used for TikTok media extraction.
	TikTokActorID string `json:"tiktok_actor_id"`

	// IGActorID is the Apify Actor ID used for Instagram media extraction.
	IGActorID string `json:"ig_actor_id"`

	// FBActorID is the Apify Actor ID used for Facebook Reel extraction.
	FBActorID string `json:"fb_actor_id"`
}

// InfluencerMonitorConfig holds the configuration for the influencer
// monitoring/discovery influencers.
type InfluencerMonitorConfig struct {
	// SeedUsernames is the fallback list of TikTok usernames used by
	// `influencer-monitor` when no influencer is tracked yet and no
	// --usernames flag is given.
	SeedUsernames []string `json:"seed_usernames"`

	// DiscoveryKeywords is the default search-term list used by
	// `influencer-discover` when run without --keywords.
	DiscoveryKeywords []string `json:"discovery_keywords"`

	// ResultsPerProfile caps how many recent videos are fetched per
	// influencer per monitor run.
	ResultsPerProfile int `json:"results_per_profile"`

	// ResultsPerKeyword caps how many videos are fetched per keyword per
	// discovery run.
	ResultsPerKeyword int `json:"results_per_keyword"`
}

// NewInfluencerMonitorConfig creates an InfluencerMonitorConfig from
// environment variables, falling back to defaults.
func NewInfluencerMonitorConfig() *InfluencerMonitorConfig {
	return &InfluencerMonitorConfig{
		SeedUsernames: getEnvSlice("INFLUENCER_SEED_USERNAMES", []string{
			"favouruju01",
			"princy_digit0",
			"healthesn",
		}),
		DiscoveryKeywords: getEnvSlice("INFLUENCER_DISCOVERY_KEYWORDS", []string{
			"santé reproductive",
			"santé sexuelle",
			"éducation sexuelle",
			"contraception",
		}),
		ResultsPerProfile: getEnvInt("INFLUENCER_RESULTS_PER_PROFILE", 20),
		ResultsPerKeyword: getEnvInt("INFLUENCER_RESULTS_PER_KEYWORD", 20),
	}
}

// IsInfluencerMonitorOK validates that Apify is configured for the TikTok
// scraper actor used by the influencer monitoring/discovery commands.
func IsInfluencerMonitorOK(c *ApifyConfig) error {
	if c == nil || c.Token == "" {
		return errors.New("APIFY_API_TOKEN is not set")
	}
	if c.TikTokActorID == "" {
		return errors.New("APIFY_TIKTOK_ACTOR_ID is not set")
	}
	return nil
}

// ASRConfig holds the configuration for the Modal ASR (Audio Transcription) service.
type ASRConfig struct {
	// Endpoint is the Modal ASR API endpoint used for audio transcription requests.
	Endpoint string `json:"endpoint"`

	// Model is the ASR model to use for transcription
	Model string `json:"model"`

	// SourceLang is the source language hint sent to the Modal ASR endpoint
	SourceLang string `json:"source_lang"`
}

// VoiceMediaConfig holds the credentials used to download inbound voice
// messages from the messaging platforms.
type VoiceMediaConfig struct {
	// TwilioAccountSID and TwilioAuthToken authenticate WhatsApp media downloads.
	TwilioAccountSID string `json:"-"`
	TwilioAuthToken  string `json:"-"`

	// TelegramBotToken authenticates Telegram getFile and file downloads.
	TelegramBotToken string `json:"-"`
}

// IsOK checks that the voice-media credentials are usable.
func (c *VoiceMediaConfig) IsOK() error {
	if (c.TwilioAccountSID == "") != (c.TwilioAuthToken == "") {
		return errors.New("TWILIO_ACCOUNT_SID and TWILIO_AUTH_TOKEN must be set together")
	}
	if c.TwilioAccountSID == "" && c.TelegramBotToken == "" {
		return errors.New(
			"set TWILIO_ACCOUNT_SID/TWILIO_AUTH_TOKEN and/or TELEGRAM_BOT_TOKEN to download voice messages",
		)
	}
	return nil
}

// ModalMeloTTSConfig holds the configuration for MeloTTS (text-to-speech)
// deployed on Modal.
type ModalMeloTTSConfig struct {
	// Endpoint is the Modal MeloTTS web endpoint used for speech synthesis requests.
	Endpoint string `json:"endpoint"`
}

// TTSConfig groups the configuration of the supported text-to-speech providers.
type TTSConfig struct {
	// ModalMeloTTSConfig is the config for MeloTTS deployed in Modal.
	ModalMeloTTSConfig ModalMeloTTSConfig `json:"modal_melotts_config"`

	// MaxPendingJobs is the maximum number of speech jobs allowed to wait in the
	// queue.
	MaxPendingJobs int `json:"max_pending_jobs"`

	// MaxWorkers is the number of speech jobs synthesized at the same time by one
	// server process.
	MaxWorkers int `json:"max_workers"`
}

// NarrativeConfig holds the configuration of the claim-to-narrative flow.
type NarrativeConfig struct {
	// ActiveWindow is how long a narrative stays active without new claims.
	ActiveWindow time.Duration `json:"active_window"`

	// MatchThreshold is the minimum cosine similarity between a claim and a
	// narrative statement for the claim to join that narrative.
	MatchThreshold float64 `json:"match_threshold"`
}

// ScreenConfig holds the configuration of the video screening job.
type ScreenConfig struct {
	// MaxConcurrency is the number of videos analyzed at the same time.
	MaxConcurrency int `json:"max_concurrency"`
}

// TranscribeConfig holds the configuration of the video transcription job.
type TranscribeConfig struct {
	// MaxConcurrency is the number of videos transcribed at the same time
	// (one Apify run and one ASR call each).
	MaxConcurrency int `json:"max_concurrency"`
}

// AnalyzeConfig holds the configuration of the video analysis job.
type AnalyzeConfig struct {
	// MaxConcurrency is the number of videos analyzed at the same time.
	MaxConcurrency int `json:"max_concurrency"`
}

// BotDefaultsConfig holds the response settings used for chats that never
// set their own.
type BotDefaultsConfig struct {
	// Tone is empty (baseline reply) or one of the known tones.
	Tone model.BotTone `json:"tone"`

	// Length is empty (baseline reply) or one of the known lengths.
	Length model.BotLength `json:"length"`
}

// NewBotDefaultsConfig creates a BotDefaultsConfig from environment variables.
// Values are trimmed and lowercased; validation happens in Config.IsOK.
func NewBotDefaultsConfig() *BotDefaultsConfig {
	tone := strings.ToLower(strings.TrimSpace(getEnv("BOT_DEFAULT_TONE", "")))
	length := strings.ToLower(strings.TrimSpace(getEnv("BOT_DEFAULT_LENGTH", "")))
	return &BotDefaultsConfig{
		Tone:   model.BotTone(tone),
		Length: model.BotLength(length),
	}
}

// MockTTSEndpointPrefix is the MODAL_TTS_ENDPOINT value prefix that selects the
// mock synthesizer instead of the real Modal endpoint
const MockTTSEndpointPrefix = "mock://"

// UseMock reports whether the mock synthesizer was explicitly selected.
func (c ModalMeloTTSConfig) UseMock() bool {
	return strings.HasPrefix(c.Endpoint, MockTTSEndpointPrefix)
}

// AgentLLMConfig holds the configuration for the agentic bot's tool-calling
type AgentLLMConfig struct {
	Enabled  bool
	Provider string `json:"provider"`
	BaseURL  string `json:"base_url"`
	Model    string `json:"model"`
	APIKey   string `json:"-"`
}

// NewAgentLLMConfig creates a new AgentLLMConfig from environment variables.
func NewAgentLLMConfig() (*AgentLLMConfig, error) {
	enabled := getEnvBool("AGENT_ENABLED", true)
	if !enabled {
		return &AgentLLMConfig{Enabled: false}, nil
	}
	baseURL := getEnv("AGENT_LLM_BASE_URL", "")
	if baseURL == "" {
		return nil, errors.New("AGENT_LLM_BASE_URL is not set")
	}
	model := getEnv("AGENT_LLM_MODEL", "")
	if model == "" {
		return nil, errors.New("AGENT_LLM_MODEL is not set")
	}
	return &AgentLLMConfig{
		Enabled:  true,
		Provider: getEnv("AGENT_LLM_PROVIDER", "openai"),
		BaseURL:  baseURL,
		Model:    model,
		APIKey:   getEnv("AGENT_LLM_API_KEY", ""),
	}, nil
}

type Config struct {
	Logger                 *slog.Logger       `json:"-"`                    // Never included in JSON (not serializable)
	LogLevel               slog.Level         `json:"log_level"`            // Log level (debug, info, warn, error)
	Env                    string             `json:"env"`                  // Environment (development, staging, production)
	JWTSecret              string             `json:"-"`                    // Never included in JSON (security)
	JWTAccessTTL           time.Duration      `json:"jwt_access_ttl"`       // Access token lifetime
	JWTRefreshTTL          time.Duration      `json:"jwt_refresh_ttl"`      // Refresh token lifetime
	PostgresURI            string             `json:"-"`                    // Never included in JSON (security - contains credentials)
	APIHost                string             `json:"api_host"`             // API host (e.g., "localhost:8000")
	FrontendHost           string             `json:"frontend_host"`        // Frontend host (e.g., "localhost:3000")
	Port                   int                `json:"port"`                 // Server port
	CORSAllowedOrigins     []string           `json:"cors_allowed_origins"` // CORS allowed origins
	CORSAllowedMethods     []string           `json:"cors_allowed_methods"` // CORS allowed methods
	StorageProvider        StorageProvider    `json:"storage_provider"`     // Storage provider (local, s3)
	S3Config               *S3Config          `json:"s3_config"`            // S3 configuration
	EmailConfig            *EmailConfig       `json:"email_config"`         // Email configuration
	ApifyConfig            *ApifyConfig       `json:"apify_config"`         // Configuration for the Apify API and media extraction actors
	ASRConfig              *ASRConfig         `json:"asr_config"`           // Configuration for the Modal ASR transcription service
	TTSConfig              *TTSConfig         `json:"tts_config"`           // Configuration for the text-to-speech providers
	VoiceMediaConfig       *VoiceMediaConfig  `json:"voice_media_config"`   // Credentials for downloading inbound voice messages
	DoclingBaseURL         string             `json:"docling_base_url"`     // Base URL of the Docling Serve instance
	VLMConfig              *VLMConfig         `json:"vlm_config"`           // VLM configuration for image captioning
	EmbeddingConfig        *EmbeddingConfig   `json:"embedding_config"`     // Embedding configuration for chunk embeddings
	ExtractionConfig       *ExtractionConfig  `json:"extraction_config"`    // Extraction configuration for atomic knowledge
	TranslationConfig      *TranslationConfig `json:"translation_config"`   // Translation configuration for bilingual chunk/fact search text
	ClaimCheckConfig       *ClaimCheckConfig  `json:"claim_check_config"`   // Claim-checking configuration (scope analysis + verdict judging)
	NarrativeConfig        *NarrativeConfig   `json:"narrative_config"`     // Configuration for the claim-to-narrative flow
	ScreenConfig           *ScreenConfig      `json:"screen_config"`        // Configuration for video screening
	TranscribeConfig       *TranscribeConfig  `json:"transcribe_config"`    // Configuration for video transcription
	AnalyzeConfig          *AnalyzeConfig     `json:"analyze_config"`       // Configuration for video analysis
	PrivacyWhitelistEmails []string           `json:"-"`                    // Emails allowed to see unredacted creator data
	BotDefaultsConfig      *BotDefaultsConfig `json:"bot_defaults_config"`  // Default bot tone/length for chats without their own settings

	// GoogleClientID is the OAuth 2.0 client ID for Google Sign-In.
	// Used server-side to verify Google ID tokens from the frontend.
	GoogleClientID string `json:"-"`

	// SentryDSN is the Data Source Name for Sentry error tracking.
	SentryDSN               string                   `json:"-"`
	BotExtractPSK           string                   `json:"-"`                         // BotExtractPSK is the Pre-Shared Key used to validate incoming extraction requests from the bot.
	BotCallbackPSK          string                   `json:"-"`                         // BotCallbackPSK is the Pre-Shared Key used to authenticate outbound callback requests sent to the bot.
	BotBaseURL              string                   `json:"bot_base_url"`              // BotBaseURL is the base URL of the external bot service used for callbacks.
	InfluencerMonitorConfig *InfluencerMonitorConfig `json:"influencer_monitor_config"` // InfluencerMonitorConfig contains the influencer monitoring settings.
}

// IsS3OK checks if the S3 configuration is valid.
func IsS3OK(c *S3Config) error {
	if c == nil {
		return errors.New("S3Config is not set")
	}
	if c.Endpoint == "" || c.AccessKey == "" || c.SecretKey == "" ||
		c.BucketName == "" {
		return errors.New("S3Config is incomplete")
	}
	return nil
}

// IsVLMOK checks if the VLM configuration is valid.
func IsVLMOK(c *VLMConfig) error {
	if c == nil {
		return errors.New("VLMConfig is not set")
	}
	if c.BaseURL == "" || c.Model == "" {
		return errors.New("VLMConfig is incomplete")
	}
	return nil
}

// IsEmbeddingOK checks if the Embedding configuration is valid.
func IsEmbeddingOK(c *EmbeddingConfig) error {
	if c == nil {
		return errors.New("EmbeddingConfig is not set")
	}
	if c.BaseURL == "" || c.Model == "" {
		return errors.New("EmbeddingConfig is incomplete")
	}
	if c.Provider != EmbeddingProviderOpenAI && c.Provider != EmbeddingProviderModalBGE {
		return fmt.Errorf(
			"EmbeddingConfig has unrecognized provider %q (expected %q or %q)",
			c.Provider, EmbeddingProviderOpenAI, EmbeddingProviderModalBGE,
		)
	}
	return nil
}

// IsExtractionOK checks if the Extraction configuration is valid.
func IsExtractionOK(c *ExtractionConfig) error {
	if c == nil {
		return errors.New("ExtractionConfig is not set")
	}
	if c.BaseURL == "" || c.Model == "" {
		return errors.New("ExtractionConfig is incomplete")
	}
	return nil
}

// IsTranslationOK checks if the Translation configuration is valid.
func IsTranslationOK(c *TranslationConfig) error {
	if c == nil {
		return errors.New("TranslationConfig is not set")
	}
	if c.BaseURL == "" || c.Model == "" {
		return errors.New("TranslationConfig is incomplete")
	}
	return nil
}

// IsClaimCheckOK checks if the ClaimCheck configuration is valid.
func IsClaimCheckOK(c *ClaimCheckConfig) error {
	if c == nil {
		return errors.New("ClaimCheckConfig is not set")
	}
	if c.BaseURL == "" || c.Model == "" {
		return errors.New("ClaimCheckConfig is incomplete")
	}
	return nil
}

// IsOK checks if the configuration is valid.
func (c *Config) IsOK() error {
	if c.PostgresURI == "" {
		return errors.New("PostgresURI is not set")
	}
	if c.JWTSecret == "" {
		return errors.New("JWTSecret is not set")
	}
	if c.EmailConfig == nil {
		return errors.New("EmailConfig is not set")
	}
	if c.Port <= 0 || c.Port > 65535 {
		return errors.New("port is invalid")
	}
	if c.JWTAccessTTL <= 0 || c.JWTRefreshTTL <= c.JWTAccessTTL {
		return errors.New("JWTAccessTTL or JWTRefreshTTL is invalid")
	}
	if c.ApifyConfig == nil || c.ApifyConfig.Token == "" {
		return errors.New("APIFY_API_TOKEN is not set")
	}
	if err := c.asrOK(); err != nil {
		return err
	}
	if err := c.ttsOK(); err != nil {
		return err
	}
	if err := c.voiceMediaOK(); err != nil {
		return err
	}
	if err := c.narrativeOK(); err != nil {
		return err
	}
	if err := c.screenOK(); err != nil {
		return err
	}
	if err := c.transcribeOK(); err != nil {
		return err
	}
	if err := c.analyzeOK(); err != nil {
		return err
	}
	return c.botDefaultsOK()
}

// asrOK checks the Modal ASR configuration.
func (c *Config) asrOK() error {
	if c.ASRConfig == nil {
		return errors.New("MODAL_ASR_ENDPOINT config is not set")
	}
	if err := validateModalEndpoint("MODAL_ASR_ENDPOINT", c.ASRConfig.Endpoint); err != nil {
		return err
	}
	if err := validateASRModel(c.ASRConfig.Model); err != nil {
		return err
	}
	return validateASRSourceLang(c.ASRConfig.SourceLang)
}

// voiceMediaOK checks the credentials used to download inbound voice messages.
func (c *Config) voiceMediaOK() error {
	if c.VoiceMediaConfig == nil {
		return errors.New("VoiceMediaConfig is not set")
	}
	return c.VoiceMediaConfig.IsOK()
}

// ttsOK checks the text-to-speech configuration.
func (c *Config) ttsOK() error {
	if c.TTSConfig == nil {
		return errors.New("TTSConfig is not set")
	}
	if n := c.TTSConfig.MaxWorkers; n < 1 {
		return fmt.Errorf("TTS_MAX_WORKERS must be at least 1, got %d", n)
	}
	if n := c.TTSConfig.MaxPendingJobs; n < 1 {
		return fmt.Errorf("TTS_MAX_PENDING_JOBS must be at least 1, got %d", n)
	}
	tts := c.TTSConfig.ModalMeloTTSConfig
	if tts.UseMock() {
		return nil
	}
	if tts.Endpoint == "" {
		return fmt.Errorf(
			"MODAL_TTS_ENDPOINT is not set (use %s to run with the mock synthesizer)",
			MockTTSEndpointPrefix,
		)
	}
	return validateModalEndpoint("MODAL_TTS_ENDPOINT", tts.Endpoint)
}

// narrativeOK checks the claim-to-narrative configuration.
func (c *Config) narrativeOK() error {
	if c.NarrativeConfig == nil {
		return errors.New("NarrativeConfig is not set")
	}
	if c.NarrativeConfig.ActiveWindow < time.Hour {
		return errors.New("NARRATIVE_ACTIVE_WINDOW_HOURS must be at least 1")
	}
	if t := c.NarrativeConfig.MatchThreshold; t <= 0 || t > 1 {
		return fmt.Errorf("NARRATIVE_MATCH_THRESHOLD must be in (0, 1], got %v", t)
	}
	return nil
}

// screenOK checks the video screening configuration.
func (c *Config) screenOK() error {
	if c.ScreenConfig == nil {
		return errors.New("ScreenConfig is not set")
	}
	if n := c.ScreenConfig.MaxConcurrency; n < 1 {
		return fmt.Errorf("SCREEN_MAX_CONCURRENCY must be at least 1, got %d", n)
	}
	return nil
}

// botDefaultsOK checks the default bot response settings.
func (c *Config) botDefaultsOK() error {
	if c.BotDefaultsConfig == nil {
		return errors.New("BotDefaultsConfig is not set")
	}
	if t := c.BotDefaultsConfig.Tone; t != "" && !t.Valid() {
		return fmt.Errorf("BOT_DEFAULT_TONE %q is not a recognized tone", t)
	}
	if l := c.BotDefaultsConfig.Length; l != "" && !l.Valid() {
		return fmt.Errorf("BOT_DEFAULT_LENGTH %q is not a recognized length", l)
	}
	return nil
}

func validateModalEndpoint(name, rawURL string) error {
	if rawURL == "" {
		return fmt.Errorf("%s is not set", name)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("%s is not a valid URL: %w", name, err)
	}
	if u.Scheme != "https" {
		return fmt.Errorf("%s must use https", name)
	}
	if !strings.HasSuffix(u.Hostname(), ".modal.run") {
		return fmt.Errorf("%s host %q is not an allowed modal.run domain", name, u.Hostname())
	}
	return nil
}

// transcribeOK checks the video transcription configuration.
func (c *Config) transcribeOK() error {
	if c.TranscribeConfig == nil {
		return errors.New("TranscribeConfig is not set")
	}
	if n := c.TranscribeConfig.MaxConcurrency; n < 1 {
		return fmt.Errorf("TRANSCRIBE_MAX_CONCURRENCY must be at least 1, got %d", n)
	}
	return nil
}

// analyzeOK checks the video analysis configuration.
func (c *Config) analyzeOK() error {
	if c.AnalyzeConfig == nil {
		return errors.New("AnalyzeConfig is not set")
	}
	if n := c.AnalyzeConfig.MaxConcurrency; n < 1 {
		return fmt.Errorf("ANALYZE_MAX_CONCURRENCY must be at least 1, got %d", n)
	}
	return nil
}

var validASRModels = map[string]bool{
	"Omnilingual ASR":                 true,
	"Whisper Small (Untrained)":       true,
	"Whisper Large-V3 (Untrained)":    true,
	"Whisper Large-V3 (Augmentation)": true,
	"Whisper Small (Augmentation)":    true,
	"Whisper Large-V3":                true,
	"Whisper Small":                   true,
}

var validSourceLangs = map[string]bool{
	"auto": true, "french": true, "english": true, "moore": true, "dioula": true,
}

func validateASRModel(model string) error {
	if !validASRModels[model] {
		return fmt.Errorf("MODAL_ASR_MODEL %q is not a recognized model", model)
	}
	return nil
}

func validateASRSourceLang(lang string) error {
	if !validSourceLangs[lang] {
		return fmt.Errorf("MODAL_ASR_SOURCE_LANG %q is not a recognized language", lang)
	}
	return nil
}

// IsProduction returns true if the environment is production.
func (c *Config) IsProduction() bool {
	// By default, empty ENV is assumed as production.
	// This is to prevent any unwanted data changes/migrations
	// that are intended for development and testing envs only.
	return c.Env == "production" || c.Env == ""
}

// IsTesting returns true if the environment is testing.
func (c *Config) IsTesting() bool {
	return c.Env == "testing"
}

// IsLocal returns true if the environment is development or testing.
func (c *Config) IsLocal() bool {
	return c.Env == "development" || c.Env == "testing"
}

// APISchemes returns the API schemes based on the APIHost.
func (c *Config) APISchemes() []string {
	schemes := []string{"http"}
	if !strings.Contains(c.APIHost, "localhost") {
		schemes[0] = "https"
	}
	return schemes
}

// splitEmails splits a comma-separated list of emails, lowercased and trimmed.
func splitEmails(s string) []string {
	var emails []string
	for e := range strings.SplitSeq(s, ",") {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			emails = append(emails, e)
		}
	}
	return emails
}

var defaultConfig *Config

// NewConfig creates a new Config instance by reading environment variables.
func NewConfig(envs ...string) *Config {
	if defaultConfig != nil {
		return defaultConfig
	}

	// Load .env file FIRST before reading any environment variables
	loadEnvFile(envs)

	// Parse basic configuration
	appLogLevelStr := getEnv("APP_LOG_LEVEL", "1")
	appLogLevel, err := strconv.Atoi(appLogLevelStr)
	if err != nil {
		appLogLevel = 1 // Default to Info level
	}
	appEnv := getEnv("APP_ENV", "development")
	logLevel := parseLogLevel(appLogLevel)
	logger := createLogger(appEnv, logLevel)

	// Parse hosts and database
	apiHost := getEnv("API_HOST", "localhost:8000")
	frontendHost := getEnv("FRONTEND_HOST", "localhost:5173")
	appDBURI := getEnv("APP_DB_URI", "")
	if appDBURI == "" {
		logger.Error("APP_DB_URI is not set! Exiting.")
	}

	// Parse JWT configuration
	appJwtSecret := getEnv("APP_JWT_SECRET", "")
	if appJwtSecret == "" {
		logger.Error("APP_JWT_SECRET is not set! Exiting.")
	}
	jwtAccessTTL := parseDuration(logger, "APP_JWT_ACCESS_TTL", defaultJWTAccessTTL)
	jwtRefreshTTL := parseDuration(logger, "APP_JWT_REFRESH_TTL", defaultJWTRefreshTTL)

	// Parse server configuration
	port := parsePort(logger)
	corsAllowedOriginsStr := getEnv("CORS_ALLOWED_ORIGINS", "*")
	allowedMethods := parseCORSMethods()

	// Parse storage provider
	storageProvider := StorageProvider(getEnv("STORAGE_PROVIDER", "local"))

	// Load S3 and Email configuration
	s3Config := new(S3Config)
	if storageProvider == S3Provider {
		s3Config = loadS3ConfigOrDefault(logger, envs...)
	}
	emailConfig := loadEmailConfigOrDefault(logger, envs...)

	// Parse Google OAuth client ID
	googleClientID := getEnv("GOOGLE_CLIENT_ID", "")

	sentryDSN := getEnv("SENTRY_DSN", "")

	// Parse Apify configuration
	apifyConfig := &ApifyConfig{
		Token:         getEnv("APIFY_API_TOKEN", ""),
		TikTokActorID: getEnv("APIFY_TIKTOK_ACTOR_ID", ""),
		IGActorID:     getEnv("APIFY_IG_ACTOR_ID", ""),
		FBActorID:     getEnv("APIFY_FB_ACTOR_ID", ""),
	}

	// Parse ASR configuration
	asrConfig := &ASRConfig{
		Endpoint:   getEnv("MODAL_ASR_ENDPOINT", ""),
		Model:      getEnv("MODAL_ASR_MODEL", "Omnilingual ASR"),
		SourceLang: getEnv("MODAL_ASR_SOURCE_LANG", "auto"),
	}

	// Parse voice-media download credentials
	voiceMediaConfig := &VoiceMediaConfig{
		TwilioAccountSID: getEnv("TWILIO_ACCOUNT_SID", ""),
		TwilioAuthToken:  getEnv("TWILIO_AUTH_TOKEN", ""),
		TelegramBotToken: getEnv("TELEGRAM_BOT_TOKEN", ""),
	}

	// Parse TTS configuration
	ttsConfig := &TTSConfig{
		ModalMeloTTSConfig: ModalMeloTTSConfig{
			Endpoint: getEnv("MODAL_TTS_ENDPOINT", ""),
		},
		MaxWorkers:     getEnvInt("TTS_MAX_WORKERS", queue.DefaultSpeechMaxWorkers),
		MaxPendingJobs: getEnvInt("TTS_MAX_PENDING_JOBS", queue.DefaultSpeechMaxPendingJobs),
	}

	narrativeConfig := &NarrativeConfig{
		ActiveWindow: time.Duration(
			getEnvInt("NARRATIVE_ACTIVE_WINDOW_HOURS", queue.DefaultNarrativeActiveWindowHours),
		) * time.Hour,
		MatchThreshold: getEnvFloat(
			"NARRATIVE_MATCH_THRESHOLD",
			queue.DefaultNarrativeMatchThreshold,
		),
	}

	screenConfig := &ScreenConfig{
		MaxConcurrency: getEnvInt("SCREEN_MAX_CONCURRENCY", queue.DefaultScreenConcurrency),
	}

	transcribeConfig := &TranscribeConfig{
		MaxConcurrency: getEnvInt(
			"TRANSCRIBE_MAX_CONCURRENCY",
			queue.DefaultTranscribeConcurrency,
		),
	}

	analyzeConfig := &AnalyzeConfig{
		MaxConcurrency: getEnvInt("ANALYZE_MAX_CONCURRENCY", queue.DefaultAnalyzeConcurrency),
	}

	botDefaultsConfig := NewBotDefaultsConfig()

	// Parse Docling configuration
	doclingBaseURL := getEnv("DOCLING_BASE_URL", "http://localhost:5001")

	// Load VLM configuration (image captioning) — no provider gate, unlike
	// S3: it's always relevant once the ingestion pipeline is active.
	vlmConfig := loadVLMConfigOrDefault(logger, envs...)

	// Load Embedding configuration (chunk embeddings) — same reasoning as VLM.
	embeddingConfig := loadEmbeddingConfigOrDefault(logger, envs...)

	// Load Extraction configuration (atomic knowledge) — same reasoning as VLM.
	extractionConfig := loadExtractionConfigOrDefault(logger, envs...)

	// Load bot-related configurations from environment variables.
	botExtractPSK := getEnv("BOT_EXTRACT_PSK", "")
	botCallbackPSK := getEnv("BOT_CALLBACK_PSK", "")
	botBaseURL := getEnv("BOT_BASE_URL", "http://localhost:3000")
	privacyWhitelistEmails := splitEmails(getEnv("PRIVACY_WHITELIST_EMAILS", ""))

	// Load InfluencerMonitor configuration
	influencerMonitorConfig := NewInfluencerMonitorConfig()

	// Load Translation configuration (bilingual chunk/fact search text) — same reasoning as VLM.
	translationConfig := loadTranslationConfigOrDefault(logger, envs...)

	// Load ClaimCheck configuration (claim-checking) — same reasoning as VLM.
	claimCheckConfig := loadClaimCheckConfigOrDefault(logger, envs...)

	defaultConfig = &Config{
		Logger:                  logger,
		LogLevel:                logLevel,
		Env:                     appEnv,
		JWTSecret:               appJwtSecret,
		JWTAccessTTL:            jwtAccessTTL,
		JWTRefreshTTL:           jwtRefreshTTL,
		PostgresURI:             appDBURI,
		APIHost:                 apiHost,
		FrontendHost:            frontendHost,
		Port:                    port,
		CORSAllowedOrigins:      strings.Split(corsAllowedOriginsStr, ","),
		CORSAllowedMethods:      allowedMethods,
		S3Config:                s3Config,
		EmailConfig:             emailConfig,
		GoogleClientID:          googleClientID,
		SentryDSN:               sentryDSN,
		StorageProvider:         storageProvider,
		ApifyConfig:             apifyConfig,
		ASRConfig:               asrConfig,
		TTSConfig:               ttsConfig,
		NarrativeConfig:         narrativeConfig,
		ScreenConfig:            screenConfig,
		TranscribeConfig:        transcribeConfig,
		AnalyzeConfig:           analyzeConfig,
		VoiceMediaConfig:        voiceMediaConfig,
		DoclingBaseURL:          doclingBaseURL,
		VLMConfig:               vlmConfig,
		EmbeddingConfig:         embeddingConfig,
		ExtractionConfig:        extractionConfig,
		BotExtractPSK:           botExtractPSK,
		BotCallbackPSK:          botCallbackPSK,
		BotBaseURL:              botBaseURL,
		TranslationConfig:       translationConfig,
		ClaimCheckConfig:        claimCheckConfig,
		InfluencerMonitorConfig: influencerMonitorConfig,
		PrivacyWhitelistEmails:  privacyWhitelistEmails,
		BotDefaultsConfig:       botDefaultsConfig,
	}
	return defaultConfig
}

// NewS3Config creates a new S3Config from environment variables.
func NewS3Config(envs ...string) (*S3Config, error) {
	// Note: .env file should already be loaded by NewConfig() before calling this.
	// This function only loads .env when called independently (e.g., in tests).
	if len(envs) > 0 && envs[0] != "" {
		source := envs[0]
		err := godotenv.Load(source)
		if err != nil {
			fmt.Printf("Warning: Failed to load .env file: %s\n", err.Error())
		} else {
			fmt.Printf("(NewS3Config) Loaded environment from: %s\n", source)
		}
	}

	endpoint := getEnv("S3_ENDPOINT", "")
	if endpoint == "" {
		return nil, errors.New("S3_ENDPOINT is not set")
	}
	region := getEnv("S3_REGION", "us-east-1")
	accessKey := getEnv("S3_ACCESS_KEY", "")
	if accessKey == "" {
		return nil, errors.New("S3_ACCESS_KEY is not set")
	}
	secretKey := getEnv("S3_SECRET", "")
	if secretKey == "" {
		return nil, errors.New("S3_SECRET is not set")
	}
	useSSLStr := getEnv("S3_USE_SSL", envTrue)
	bucketName := getEnv("S3_BUCKET_NAME", "")
	if bucketName == "" {
		return nil, errors.New("S3_BUCKET_NAME is not set")
	}
	return &S3Config{
		Endpoint:   endpoint,
		Region:     region,
		AccessKey:  accessKey,
		SecretKey:  secretKey,
		BucketName: bucketName,
		UseSSL:     useSSLStr == envTrue,
	}, nil
}

// NewVLMConfig creates a new VLMConfig from environment variables.
func NewVLMConfig(envs ...string) (*VLMConfig, error) {
	// Note: .env file should already be loaded by NewConfig() before calling this.
	// This function only loads .env when called independently (e.g., in tests).
	if len(envs) > 0 && envs[0] != "" {
		source := envs[0]
		if err := godotenv.Load(source); err != nil {
			fmt.Printf("Warning: Failed to load .env file: %s\n", err.Error())
		} else {
			fmt.Printf("(NewVLMConfig) Loaded environment from: %s\n", source)
		}
	}

	baseURL := getEnv("VLM_BASE_URL", "")
	if baseURL == "" {
		return nil, errors.New("VLM_BASE_URL is not set")
	}
	model := getEnv("VLM_MODEL", "")
	if model == "" {
		return nil, errors.New("VLM_MODEL is not set")
	}
	return &VLMConfig{
		BaseURL: baseURL,
		Model:   model,
		APIKey:  getEnv("VLM_API_KEY", ""),
	}, nil
}

// NewEmbeddingConfig creates a new EmbeddingConfig from environment variables.
func NewEmbeddingConfig(envs ...string) (*EmbeddingConfig, error) {
	// Note: .env file should already be loaded by NewConfig() before calling this.
	// This function only loads .env when called independently (e.g., in tests).
	if len(envs) > 0 && envs[0] != "" {
		source := envs[0]
		if err := godotenv.Load(source); err != nil {
			fmt.Printf("Warning: Failed to load .env file: %s\n", err.Error())
		} else {
			fmt.Printf("(NewEmbeddingConfig) Loaded environment from: %s\n", source)
		}
	}

	baseURL := getEnv("EMBEDDING_BASE_URL", "")
	if baseURL == "" {
		return nil, errors.New("EMBEDDING_BASE_URL is not set")
	}
	model := getEnv("EMBEDDING_MODEL", "")
	if model == "" {
		return nil, errors.New("EMBEDDING_MODEL is not set")
	}
	provider := getEnv("EMBEDDING_PROVIDER", EmbeddingProviderOpenAI)
	return &EmbeddingConfig{
		BaseURL:  baseURL,
		Model:    model,
		APIKey:   getEnv("EMBEDDING_API_KEY", ""),
		Provider: provider,
	}, nil
}

// NewExtractionConfig creates a new ExtractionConfig from environment variables.
func NewExtractionConfig(envs ...string) (*ExtractionConfig, error) {
	// Note: .env file should already be loaded by NewConfig() before calling this.
	// This function only loads .env when called independently (e.g., in tests).
	if len(envs) > 0 && envs[0] != "" {
		source := envs[0]
		if err := godotenv.Load(source); err != nil {
			fmt.Printf("Warning: Failed to load .env file: %s\n", err.Error())
		} else {
			fmt.Printf("(NewExtractionConfig) Loaded environment from: %s\n", source)
		}
	}

	baseURL := getEnv("EXTRACTION_BASE_URL", "")
	if baseURL == "" {
		return nil, errors.New("EXTRACTION_BASE_URL is not set")
	}
	model := getEnv("EXTRACTION_MODEL", "")
	if model == "" {
		return nil, errors.New("EXTRACTION_MODEL is not set")
	}
	concurrency, err := strconv.Atoi(getEnv("EXTRACTION_CONCURRENCY", ""))
	if err != nil || concurrency <= 0 {
		concurrency = defaultExtractionConcurrency
	}
	return &ExtractionConfig{
		BaseURL:     baseURL,
		Model:       model,
		APIKey:      getEnv("EXTRACTION_API_KEY", ""),
		Concurrency: concurrency,
	}, nil
}

// defaultExtractionConcurrency is used when EXTRACTION_CONCURRENCY is unset
// or invalid (non-numeric, zero, or negative).
const defaultExtractionConcurrency = 5

// NewTranslationConfig creates a new TranslationConfig from environment variables.
func NewTranslationConfig(envs ...string) (*TranslationConfig, error) {
	// Note: .env file should already be loaded by NewConfig() before calling this.
	// This function only loads .env when called independently (e.g., in tests).
	if len(envs) > 0 && envs[0] != "" {
		source := envs[0]
		if err := godotenv.Load(source); err != nil {
			fmt.Printf("Warning: Failed to load .env file: %s\n", err.Error())
		} else {
			fmt.Printf("(NewTranslationConfig) Loaded environment from: %s\n", source)
		}
	}

	baseURL := getEnv("TRANSLATION_BASE_URL", "")
	if baseURL == "" {
		return nil, errors.New("TRANSLATION_BASE_URL is not set")
	}
	model := getEnv("TRANSLATION_MODEL", "")
	if model == "" {
		return nil, errors.New("TRANSLATION_MODEL is not set")
	}
	concurrency, err := strconv.Atoi(getEnv("TRANSLATION_CONCURRENCY", ""))
	if err != nil || concurrency <= 0 {
		concurrency = defaultTranslationConcurrency
	}
	return &TranslationConfig{
		BaseURL:     baseURL,
		Model:       model,
		APIKey:      getEnv("TRANSLATION_API_KEY", ""),
		Concurrency: concurrency,
	}, nil
}

// defaultTranslationConcurrency is used when TRANSLATION_CONCURRENCY is unset
// or invalid (non-numeric, zero, or negative).
const defaultTranslationConcurrency = 5

// NewClaimCheckConfig creates a new ClaimCheckConfig from environment variables.
func NewClaimCheckConfig(envs ...string) (*ClaimCheckConfig, error) {
	// Note: .env file should already be loaded by NewConfig() before calling this.
	// This function only loads .env when called independently (e.g., in tests).
	if len(envs) > 0 && envs[0] != "" {
		source := envs[0]
		if err := godotenv.Load(source); err != nil {
			fmt.Printf("Warning: Failed to load .env file: %s\n", err.Error())
		} else {
			fmt.Printf("(NewClaimCheckConfig) Loaded environment from: %s\n", source)
		}
	}

	baseURL := getEnv("CLAIM_CHECK_BASE_URL", "")
	if baseURL == "" {
		return nil, errors.New("CLAIM_CHECK_BASE_URL is not set")
	}
	model := getEnv("CLAIM_CHECK_MODEL", "")
	if model == "" {
		return nil, errors.New("CLAIM_CHECK_MODEL is not set")
	}
	return &ClaimCheckConfig{
		BaseURL: baseURL,
		Model:   model,
		APIKey:  getEnv("CLAIM_CHECK_API_KEY", ""),
	}, nil
}

// NewEmailConfig creates a new EmailConfig from environment variables.
func NewEmailConfig(envs ...string) (*EmailConfig, error) {
	// Note: .env file should already be loaded by NewConfig() before calling this.
	// This function only loads .env when called independently (e.g., in tests).
	if len(envs) > 0 && envs[0] != "" {
		source := envs[0]
		if err := godotenv.Load(source); err != nil {
			fmt.Printf("Warning: Failed to load .env file: %s\n", err.Error())
		} else {
			fmt.Printf("(NewEmailConfig) Loaded environment from: %s\n", source)
		}
	}

	txProvider := Provider(getEnv("EMAIL_PROVIDER_TRANSACTIONAL", "mock"))

	validProviders := map[Provider]bool{
		ProviderMock:    true,
		ProviderMailHog: true,
		ProviderSMTP:    true,
	}

	if !validProviders[txProvider] {
		return nil, fmt.Errorf("invalid EMAIL_PROVIDER_TRANSACTIONAL: %s", txProvider)
	}

	// Shared values
	fromName := getEnv("EMAIL_FROM_NAME", "Planet League")
	fromAddress := getEnv("EMAIL_FROM_ADDRESS", "noreply@planetleague.com")

	smtpHost := getEnv("SMTP_HOST", "localhost")
	smtpPortStr := getEnv("SMTP_PORT", "1025")
	smtpPort, err := strconv.Atoi(smtpPortStr)
	smtpUsername := getEnv("SMTP_USERNAME", "")
	smtpPassword := getEnv("SMTP_PASSWORD", "")
	if err != nil {
		return nil, fmt.Errorf("invalid SMTP_PORT: %s", smtpPortStr)
	}

	return &EmailConfig{
		Transactional: TransactionalEmailConfig{
			Provider:     txProvider,
			FromName:     fromName,
			FromAddress:  fromAddress,
			SMTPHost:     smtpHost,
			SMTPPort:     smtpPort,
			SMTPUsername: smtpUsername,
			SMTPPassword: smtpPassword,
		},
	}, nil
}
