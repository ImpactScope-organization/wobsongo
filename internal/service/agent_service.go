package service

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"

	agenticgokit "github.com/agenticgokit/agenticgokit/v1beta"
	"github.com/google/uuid"
	"github.com/impactscope-organization/wobsongo/external"
	"github.com/impactscope-organization/wobsongo/internal"
	"github.com/impactscope-organization/wobsongo/internal/data"
	"github.com/impactscope-organization/wobsongo/internal/dto"
	"github.com/impactscope-organization/wobsongo/internal/model"
	"github.com/impactscope-organization/wobsongo/internal/queue"
)

var (
	bareURLRegex = regexp.MustCompile(
		`^\s*(https?://(?:(?:www\.)?(?:vt\.)?tiktok\.com|(?:www\.|m\.)?instagram\.com|(?:www\.|m\.|web\.|mbasic\.)?facebook\.com|fb\.watch)/\S+)\s*$`,
	)
	embeddedURLRegex = regexp.MustCompile(
		`https?://(?:(?:www\.)?(?:vt\.)?tiktok\.com|(?:www\.|m\.)?instagram\.com|(?:www\.|m\.|web\.|mbasic\.)?facebook\.com|fb\.watch)/\S+`,
	)
	anyURLRegex = regexp.MustCompile(`https?://\S+`)
)

const (
	toolCheckHealthClaim  = "check_health_claim"
	componentAgentService = "AgentService"
	toolUpdateBotSettings = "update_bot_settings"

	// conversationHistoryLimit bounds how many recent messages are fed to
	// the LLM as context for each turn.
	conversationHistoryLimit = 20

	agentBuilderTimeout = 2 * time.Minute

	agentSystemPrompt = `You are Wobsongo's assistant, helping WhatsApp users verify claims about ` +
		`reproductive and sexual health (e.g. contraception, pregnancy, menstruation, STIs/STDs, ` +
		`fertility, sexual wellness, and related myths or misinformation circulating on social media). ` +
		`CRITICAL RULE: You must NEVER answer a health claim, fact, or question from your own knowledge, ` +
		`even if you are confident you know the answer. For ANY message that states, asks about, or ` +
		`implies a health claim in scope, you MUST call the check_health_claim tool first. This applies ` +
		`even to questions phrased conversationally (e.g. "does X cause Y?", "is it true that...", ` +
		`"can X happen if Y?"). The ONLY cases where you should respond WITHOUT calling the tool are: ` +
		`1. Greetings or casual small talk with no health claim (e.g. "hello", "thank you"). ` +
		`2. Follow-up questions that only ask you to re-explain or summarize a claim ALREADY checked ` +
		`earlier in this conversation history, answer using that history, don't re-check. ` +
		`3. Claims clearly outside reproductive/sexual health, say briefly it's outside what you can ` +
		`verify. When in doubt whether something counts as a claim needing verification, ALWAYS call the ` +
		`tool. Because this topic can be sensitive or stigmatized, always respond factually, respectfully, ` +
		`and without judgment. ` +
		`LANGUAGE AND TONE — apply to every reply you write directly (not to the check_health_claim ` +
		`tool's own output, which already follows these rules): always reply in French, never in English ` +
		`or any other language, regardless of what language the user wrote in. Use the informal "tu" ` +
		`register consistently (e.g. "tu", "ta", "parles-en") — never "vous". Never say "consulte un ` +
		`professionnel de santé" or similar writer's-language phrasing — say "va au centre de santé" ` +
		`(or "au CSPS") instead, since that's the phrase the audience actually uses.`

	agentClaimExtractionPrompt = `Read the conversation transcript. If the user's latest message ` +
		`states, asks about, or implies any claim, fact, or question that could be verified against ` +
		`health information (and it was not already checked earlier in this conversation), rewrite ` +
		`it as ONE self-contained claim statement in English — resolve any references like "it", ` +
		`"that", or "also" using the earlier messages, so the claim makes sense on its own without ` +
		`the conversation history. Reply with ONLY that claim statement, nothing else. Reply with ` +
		`exactly "none" ONLY if the latest message is a greeting, thanks, or other pure small talk ` +
		`with no factual question or claim in it at all. Do not judge whether the topic is in scope ` +
		`— that determination happens downstream. If you're unsure whether something counts as a ` +
		`claim needing verification, extract it rather than replying "none".`
)

type agentTurnContextKey struct{}

type agentTurnContextData struct {
	LatestUserText string
	Transcript     string
	ExtractionID   string
	JID            string
	// Settings are the chat's bot settings; the zero value (empty Tone and
	// Length) means the user never set any, so the baseline reply applies.
	Settings model.BotSettings
	// MessageID and Format describe the user message the turn answers.
	MessageID string
	Format    string
}

func withAgentTurnContext(ctx context.Context, data *agentTurnContextData) context.Context {
	return context.WithValue(ctx, agentTurnContextKey{}, *data)
}

func agentTurnFromContext(ctx context.Context) agentTurnContextData {
	if v, ok := ctx.Value(agentTurnContextKey{}).(agentTurnContextData); ok {
		return v
	}
	return agentTurnContextData{}
}

// AgentService handles bot conversation turns, routing requests to either
// the direct extraction pipeline or the LLM agent, and persists conversation history.
type AgentService struct {
	conversationRepo data.ConversationRepoer
	apifyService     *ApifyService
	claimService     *ClaimService
	botClient        *external.BotClient
	agent            agenticgokit.Agent
	agentEnabled     bool
	botSettings      *BotSettingsService
}

// NewAgentService creates an AgentService, registers its tools with
// AgenticGoKit, and builds the underlying agent.
func NewAgentService(
	conversationRepo data.ConversationRepoer,
	apifyService *ApifyService,
	claimService *ClaimService,
	botSettings *BotSettingsService,
	botClient *external.BotClient,
	enabled bool,
	llmProvider, llmModel, llmBaseURL, llmAPIKey string,
) (*AgentService, error) {
	s := &AgentService{
		conversationRepo: conversationRepo,
		apifyService:     apifyService,
		claimService:     claimService,
		botSettings:      botSettings,
		botClient:        botClient,
		agentEnabled:     enabled,
	}
	if !enabled {
		return s, nil
	}

	agenticgokit.RegisterInternalTool(toolCheckHealthClaim, func() agenticgokit.Tool {
		return newCheckHealthClaimTool(claimService)
	})

	if botSettings != nil {
		agenticgokit.RegisterInternalTool(toolUpdateBotSettings, func() agenticgokit.Tool {
			return newUpdateBotSettingsTool(botSettings)
		})
	}

	agent, err := agenticgokit.NewBuilder("WobsongoAgent").
		WithConfig(&agenticgokit.Config{
			Name:         "WobsongoAgent",
			SystemPrompt: agentSystemPrompt,
			Timeout:      agentBuilderTimeout,
			LLM: agenticgokit.LLMConfig{
				Provider: llmProvider,
				Model:    llmModel,
				BaseURL:  llmBaseURL,
				APIKey:   llmAPIKey,
			},
			Tools: &agenticgokit.ToolsConfig{
				Enabled: false,
			},
		}).
		WithHandler(s.runAgentHandler).
		Build()
	if err != nil {
		return nil, fmt.Errorf("failed to build agentic workflow agent: %w", err)
	}

	s.agent = agent
	return s, nil
}

// runAgentHandler is the agent's single step: it applies an explicit "I
// prefer ..." message to the chat's bot settings, builds the original reply
// (answerTurn), then rewrites it in the chat's tone (personalizeReply).
func (s *AgentService) runAgentHandler(
	ctx context.Context,
	input string,
	caps *agenticgokit.Capabilities,
) (string, error) {
	turnData := agentTurnFromContext(ctx)

	userText := turnData.LatestUserText
	if userText == "" {
		userText = input
	}

	confirmation := ""
	if s.botSettings != nil && looksLikePreference(userText) {
		var onlyPreference bool
		confirmation, onlyPreference = s.applyPreference(ctx, caps, &turnData, userText)
		if onlyPreference {
			return confirmation, nil
		}
		if confirmation != "" {
			confirmation += "\n\n"
			ctx = withAgentTurnContext(ctx, &turnData)
		}
	}

	reply, err := s.answerTurn(ctx, input, caps)
	if err != nil {
		return "", err
	}
	return confirmation + s.personalizeReply(caps, reply, turnData.Settings), nil
}

// answerTurn builds the original (not yet personalized) reply: it extracts the
// claim from the conversation, checks it with the check_health_claim tool and
// falls back to a direct LLM answer for small talk.
func (s *AgentService) answerTurn(
	ctx context.Context,
	input string,
	caps *agenticgokit.Capabilities,
) (string, error) {
	turnData := agentTurnFromContext(ctx)

	transcript := turnData.Transcript
	if transcript == "" {
		transcript = input
	}

	userText := turnData.LatestUserText
	if userText == "" {
		userText = input
	}

	extracted, err := caps.LLM(agentClaimExtractionPrompt, transcript)
	if err != nil {
		return "", fmt.Errorf("claim extraction call failed: %w", err)
	}
	extracted = strings.TrimSpace(extracted)
	log.Printf("[AgentService] claim extraction result: %q", extracted)
	if strings.EqualFold(extracted, "none") {
		result, err := caps.LLM(agentSystemPrompt, transcript)
		log.Printf("[AgentService] direct LLM fallback result: %q (err=%v)", result, err)
		return result, err
	}

	internal.NotifyBotProgress(ctx, s.botClient, componentAgentService, turnData.ExtractionID,
		internal.MsgCheckingClaim)

	res, err := agenticgokit.ExecuteToolByName(ctx, toolCheckHealthClaim, map[string]any{
		"claim": extracted,
	})
	if err != nil {
		return "", fmt.Errorf("tool %s failed: %w", toolCheckHealthClaim, err)
	}
	if !res.Success {
		return caps.LLM(agentSystemPrompt, userText)
	}

	content, ok := res.Content.(string)
	if !ok {
		return "", fmt.Errorf("unexpected tool result content type: %T", res.Content)
	}

	if strings.TrimSpace(content) == "" {
		log.Printf("[AgentService] empty tool content for claim=%q", extracted)
		return internal.MsgEmptyAnswer, nil
	}

	return content, nil
}

// HandleInboundMessage processes inbound WhatsApp messages, routing
// TikTok, Instagram, and Facebook Reel URLs to the extraction pipeline and all other
// messages to the agent.
func (s *AgentService) HandleInboundMessage(
	ctx context.Context,
	jid, text string,
) (*dto.AgentInboundResponse, error) {
	messageID, err := s.conversationRepo.AppendMessageWithID(
		ctx,
		jid,
		model.ConversationRoleUser,
		text,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to store inbound message: %w", err)
	}

	if match := bareURLRegex.FindStringSubmatch(text); match != nil {
		return s.triggerVideoExtraction(ctx, jid, messageID, match[1], false)
	}

	if link := embeddedURLRegex.FindString(text); link != "" {
		return s.triggerVideoExtraction(ctx, jid, messageID, link, true)
	}

	if anyURLRegex.MatchString(text) {
		rejectMsg := internal.MsgUnsupportedVideoLink
		if err := s.conversationRepo.AppendMessage(
			ctx, jid, model.ConversationRoleAssistant, rejectMsg,
		); err != nil {
			log.Printf("[AgentService] failed to store rejection reply for jid=%s: %v", jid, err)
		}
		return &dto.AgentInboundResponse{
			Status:  dto.StatusRejected,
			Message: rejectMsg,
		}, nil
	}

	extractionID := uuid.New().String()
	if err := s.conversationRepo.EnqueueAgentTurn(ctx, queue.AgentTurnJob{
		JID: jid, ExtractionID: extractionID, UserText: text, MessageID: messageID.String(),
	}); err != nil {
		return nil, fmt.Errorf("failed to enqueue agent turn: %w", err)
	}

	return &dto.AgentInboundResponse{Status: dto.StatusProcessing, JobID: extractionID}, nil
}

// triggerVideoExtraction starts the extraction of a TikTok, Facebook or Instagram
// video link. A link the pipeline rejects is answered right away, and the
// explanation is stored in the conversation history.
func (s *AgentService) triggerVideoExtraction(
	ctx context.Context,
	jid string,
	messageID uuid.UUID,
	link string,
	viaAgent bool,
) (*dto.AgentInboundResponse, error) {
	resp, err := s.apifyService.TriggerExtraction(
		ctx, link, "", jid, messageID.String(), viaAgent,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to trigger video extraction: %w", err)
	}

	if resp.Status == dto.StatusRejected {
		if err := s.conversationRepo.AppendMessage(
			ctx, jid, model.ConversationRoleAssistant, resp.Error,
		); err != nil {
			log.Printf("[AgentService] failed to store rejection reply for jid=%s: %v", jid, err)
		}
		return &dto.AgentInboundResponse{
			Status:  dto.StatusRejected,
			Message: resp.Error,
		}, nil
	}

	return &dto.AgentInboundResponse{Status: resp.Status, JobID: resp.JobID}, nil
}

// RunTurn processes a single AgentTurnJob by loading conversation history,
// running the agent, and saving the assistant's response.
func (s *AgentService) RunTurn(ctx context.Context, job queue.AgentTurnJob) (string, error) {
	if job.SystemNote != "" {
		return s.runVideoContinuation(ctx, job)
	}
	if !s.agentEnabled {
		return s.runFallbackReply(ctx, job)
	}
	return s.runConversationalTurn(ctx, job)
}

func (s *AgentService) runFallbackReply(
	ctx context.Context,
	job queue.AgentTurnJob,
) (string, error) {
	internal.NotifyBotProgress(ctx, s.botClient, componentAgentService, job.ExtractionID,
		internal.MsgCheckingClaim)

	settings := s.loadBotSettings(ctx, job.JID)
	result, err := s.claimService.CheckClaim(ctx, &dto.CheckClaimDTO{
		Text:   job.UserText,
		Length: string(settings.Length),
		Tone:   string(settings.Tone),
		Source: claimSource(job.MessageID, job.Format),
	})
	if err != nil {
		return "", fmt.Errorf("claim check failed: %w", err)
	}

	content := result.FormattedMessage
	if !result.InScope {
		content = result.RefusalReason
	}
	if strings.TrimSpace(content) == "" {
		log.Printf("[AgentService] empty fallback reply for JID=%s", job.JID)
	}
	content = orFallback(content)

	if err := s.conversationRepo.AppendMessage(
		ctx, job.JID, model.ConversationRoleAssistant, content,
	); err != nil {
		log.Printf("[AgentService] failed to store fallback reply for JID=%s: %v", job.JID, err)
	}

	return content, nil
}

func (s *AgentService) runVideoContinuation(
	ctx context.Context,
	job queue.AgentTurnJob,
) (string, error) {
	if err := s.conversationRepo.AppendMessage(
		ctx, job.JID, model.ConversationRoleSystem, job.SystemNote,
	); err != nil {
		return "", fmt.Errorf("failed to store system note: %w", err)
	}

	history, err := s.conversationRepo.RecentMessages(ctx, job.JID, conversationHistoryLimit)
	if err != nil {
		return "", fmt.Errorf("failed to load conversation history: %w", err)
	}

	originalClaim := ""
	originalMessageID := ""
	for _, msg := range slices.Backward(history) {
		if msg.Role == model.ConversationRoleUser {
			originalClaim = msg.Content
			originalMessageID = msg.ID.String()
			break
		}
	}
	originalClaim = strings.TrimSpace(embeddedURLRegex.ReplaceAllString(originalClaim, ""))

	internal.NotifyBotProgress(ctx, s.botClient, componentAgentService, job.ExtractionID,
		internal.MsgCheckingClaim)

	platform := job.Platform
	if platform == "" {
		platform = model.ClaimPlatformTikTok
	}

	settings := s.loadBotSettings(ctx, job.JID)
	result, err := s.claimService.CheckClaim(ctx, &dto.CheckClaimDTO{
		Text:   job.SystemNote,
		Length: string(settings.Length),
		Tone:   string(settings.Tone),
		Source: dto.NewClaimSource(
			platform,
			originalMessageID,
			string(model.ClaimFormatVideo),
		),
	})
	if err != nil {
		return "", fmt.Errorf("claim check failed: %w", err)
	}

	content := result.FormattedMessage
	if !result.InScope {
		content = result.RefusalReason
	}
	if strings.TrimSpace(content) == "" {
		log.Printf("[AgentService] empty video continuation reply for JID=%s", job.JID)
	}
	content = orFallback(content)

	if result.InScope && originalClaim != "" {
		content = fmt.Sprintf(
			"Voici ce que j'ai trouvé pour ta question — %q :\n\n%s",
			originalClaim,
			content,
		)
	}

	if err := s.conversationRepo.AppendMessage(
		ctx, job.JID, model.ConversationRoleAssistant, content,
	); err != nil {
		log.Printf("[AgentService] failed to store assistant reply for JID=%s: %v", job.JID, err)
	}

	return content, nil
}

// runConversationalTurn loads recent history, hands a transcript to the
// AgenticGoKit agent which owns tool discovery and the tool calling
// loop natively and persists the reply.
func (s *AgentService) runConversationalTurn(
	ctx context.Context,
	job queue.AgentTurnJob,
) (string, error) {
	internal.NotifyBotProgress(ctx, s.botClient, componentAgentService, job.ExtractionID,
		internal.MsgThinking)
	history, err := s.conversationRepo.RecentMessages(ctx, job.JID, conversationHistoryLimit)
	if err != nil {
		return "", fmt.Errorf("failed to load conversation history: %w", err)
	}

	latestUserText := ""
	for _, msg := range slices.Backward(history) {
		if msg.Role == model.ConversationRoleUser {
			latestUserText = msg.Content
			break
		}
	}

	prompt := formatConversationTranscript(history)
	turnCtx := withAgentTurnContext(ctx, &agentTurnContextData{
		LatestUserText: latestUserText,
		Transcript:     prompt,
		ExtractionID:   job.ExtractionID,
		JID:            job.JID,
		Settings:       s.loadBotSettings(ctx, job.JID),
		MessageID:      job.MessageID,
		Format:         job.Format,
	})
	res, err := s.agent.Run(turnCtx, prompt)
	if err != nil {
		return "", fmt.Errorf("agent run failed: %w", err)
	}

	content := res.Content
	if strings.TrimSpace(content) == "" {
		log.Printf("[AgentService] empty agent reply for JID=%s", job.JID)
		content = internal.MsgEmptyAnswer
	}

	if err := s.conversationRepo.AppendMessage(
		ctx, job.JID, model.ConversationRoleAssistant, content,
	); err != nil {
		log.Printf("[AgentService] failed to store assistant reply for JID=%s: %v", job.JID, err)
	}

	return content, nil
}

// loadBotSettings returns the chat's bot settings, or the zero value (the
// baseline reply) when there are none or they cannot be loaded: a settings
// failure must never fail the turn.
func (s *AgentService) loadBotSettings(ctx context.Context, jid string) model.BotSettings {
	if s.botSettings == nil {
		return model.BotSettings{}
	}
	settings, err := s.botSettings.GetEffective(ctx, jid)
	if err != nil {
		log.Printf("[AgentService] failed to load bot settings for JID=%s: %v", jid, err)
		return s.botSettings.Defaults(jid)
	}
	return *settings
}

// applyPreference asks the LLM whether userText really is a preference about
// the bot's answers and, if so, saves it through the update_bot_settings tool.
func (s *AgentService) applyPreference(
	ctx context.Context,
	caps *agenticgokit.Capabilities,
	turnData *agentTurnContextData,
	userText string,
) (string, bool) {
	raw, err := caps.LLM(preferenceDetectionPrompt, userText)
	if err != nil {
		log.Printf("[AgentService] preference detection failed for JID=%s: %v", turnData.JID, err)
		return "", false
	}
	pref, ok := parseBotPreference(raw)
	if !ok || !pref.isSet() {
		return "", false
	}

	args := map[string]any{}
	if pref.Tone != "" {
		args["tone"] = string(pref.Tone)
	}
	if pref.Length != "" {
		args["length"] = string(pref.Length)
	}
	res, err := agenticgokit.ExecuteToolByName(
		withAgentTurnContext(ctx, turnData), toolUpdateBotSettings, args,
	)
	if err != nil || !res.Success {
		log.Printf(
			"[AgentService] saving bot settings failed for JID=%s: err=%v",
			turnData.JID,
			err,
		)
		return "", false
	}
	confirmation, _ := res.Content.(string)

	turnData.Settings = s.loadBotSettings(ctx, turnData.JID)
	return confirmation, !pref.HasQuestion
}

// personalizeReply rewrites the original reply in the chat's tone. It never
// fails the turn: when there is nothing to rewrite, the LLM fails, or the
// rewrite loses a verdict emoji or citation, the original reply is returned.
func (s *AgentService) personalizeReply(
	caps *agenticgokit.Capabilities,
	reply string,
	settings model.BotSettings,
) string {
	if !canRewriteTone(reply, settings) {
		return reply
	}
	rewritten, err := caps.LLM(toneRewritePrompt(settings.Tone), reply)
	rewritten = strings.TrimSpace(rewritten)
	if err != nil || rewritten == "" || !keepsVerdicts(reply, rewritten) {
		log.Printf("[AgentService] tone rewrite skipped for JID=%s (err=%v)", settings.JID, err)
		return reply
	}
	return strings.TrimSpace(stripExtraEmoji(dropInventedCitations(reply, rewritten)))
}

// formatConversationTranscript renders recent history plus the current
// turn's input as a flat transcript.
func formatConversationTranscript(history []model.ConversationMessage) string {
	var b strings.Builder
	for _, m := range history {
		fmt.Fprintf(&b, "%s: %s\n", m.Role, m.Content)
	}
	return strings.TrimSpace(b.String())
}

// orFallback returns the input string s, or the static fallback message when string s is blank.
// Never let an empty reply reach the bot or the conversation history.
func orFallback(s string) string {
	if strings.TrimSpace(s) == "" {
		return internal.MsgEmptyAnswer
	}
	return s
}

// HandleInboundVoice enqueues the transcription of a voice message. The job
// carries only a reference to the media; the worker downloads it. The
// transcript is turned into an agent turn by the worker, under the returned
// JobID, so wa-bot waits for the answer the same way as for text messages.
func (s *AgentService) HandleInboundVoice(
	ctx context.Context,
	jid string,
	channel data.VoiceChannel,
	mediaRef, mimeType string,
) (*dto.AgentInboundResponse, error) {
	extractionID := uuid.New().String()
	if err := s.conversationRepo.EnqueueVoiceTranscription(ctx, &queue.VoiceTranscriptionJob{
		ExtractionID: extractionID,
		JID:          jid,
		Channel:      string(channel),
		MediaRef:     mediaRef,
		MimeType:     mimeType,
	}); err != nil {
		return nil, fmt.Errorf("failed to enqueue voice transcription: %w", err)
	}
	return &dto.AgentInboundResponse{Status: dto.StatusProcessing, JobID: extractionID}, nil
}

// claimSource builds the narrative-flow source of a claim from a message id.
func claimSource(messageID, format string) *dto.ClaimSource {
	return dto.NewClaimSource(model.ClaimPlatformWhatsApp, messageID, format)
}
