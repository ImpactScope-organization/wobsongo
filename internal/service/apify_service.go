package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/impactscope-organization/wobsongo/external"
	"github.com/impactscope-organization/wobsongo/internal"
	"github.com/impactscope-organization/wobsongo/internal/data"
	"github.com/impactscope-organization/wobsongo/internal/dto"
	"github.com/impactscope-organization/wobsongo/internal/model"
	"github.com/impactscope-organization/wobsongo/internal/queue"
)

const (
	// componentApifyService is the name used in logs and bot notifications.
	componentApifyService = "ApifyService"

	// apifyEventRunSucceeded represents the expected webhook event type for a successfully completed actor run.
	apifyEventRunSucceeded = "ACTOR.RUN.SUCCEEDED"

	// apifyStatusSucceeded represents the expected resource status for a successfully completed actor run.
	apifyStatusSucceeded = "SUCCEEDED"

	// instagramDatasetFields limits the dataset items to the fields the bot
	// uses; the full item carries comments and many profile picture links.
	instagramDatasetFields = "inputUrl,id,type,productType,shortCode,caption,hashtags," +
		"likesCount,videoPlayCount,timestamp,displayUrl,videoUrl,audioUrl," +
		"ownerUsername,ownerFullName,errorDescription"

	// facebookDatasetFields limits the dataset items to the fields the bot uses.
	facebookDatasetFields = "reel,enrich,_metadata,derived"
)

type ApifyService struct {
	apifyRepo      data.ApifyRepoer
	videoRepo      data.VideoRepoer
	videoService   *VideoService
	httpClient     data.HTTPClient
	botClient      *external.BotClient
	apifyToken     string
	baseWebhookURL string
}

// reelDataset holds what differs between platforms when processing the
// dataset of a finished Apify run.
type reelDataset[T any] struct {
	// name is the platform name used in error messages.
	name string

	// fetch reads the dataset items.
	fetch func(ctx context.Context, datasetID string) ([]T, error)

	// save stores the items and enqueues their transcription.
	save func(ctx context.Context, items []T) error

	// errNone is returned by save when no item was usable.
	errNone error

	// noneMsg is the message sent to the user in that case.
	noneMsg string
}

// NewApifyService creates a new ApifyService.
func NewApifyService(
	apifyRepo data.ApifyRepoer,
	videoRepo data.VideoRepoer,
	videoService *VideoService,
	httpClient data.HTTPClient,
	botClient *external.BotClient,
	apifyToken string,
	baseWebhookURL string,
) *ApifyService {
	return &ApifyService{
		apifyRepo:      apifyRepo,
		videoRepo:      videoRepo,
		videoService:   videoService,
		httpClient:     httpClient,
		botClient:      botClient,
		apifyToken:     apifyToken,
		baseWebhookURL: baseWebhookURL,
	}
}

// rejectedLinkMessage is the explanation sent to the user for a link the
// pipeline cannot process.
func rejectedLinkMessage(err error) string {
	switch {
	case errors.Is(err, ErrNotInstagramReel):
		return internal.MsgNotInstagramReel
	case errors.Is(err, ErrNotFacebookVideo):
		return internal.MsgNotFacebookVideo
	default:
		return internal.MsgUnsupportedVideoLink
	}
}

// TriggerExtraction handles two request shapes: a video URL (transcribe ->
// claim-check the transcript once ready) or a free-text question
// (claim-check directly).
func (s *ApifyService) TriggerExtraction(
	ctx context.Context,
	targetURL string,
	question string,
	jid string,
	messageID string,
	viaAgent bool,
) (*dto.ExtractResponse, error) {
	if question != "" {
		extractionID := uuid.New().String()
		if err := s.videoRepo.EnqueueClaimCheckJob(ctx, queue.ClaimCheckJob{
			ExtractionID: extractionID,
			Text:         question,
			JID:          jid,
			MessageID:    messageID,
		}); err != nil {
			return nil, fmt.Errorf("failed to enqueue claim check: %w", err)
		}
		return &dto.ExtractResponse{Status: dto.StatusProcessing, JobID: extractionID}, nil
	}

	// Recognize the platform and normalize the link, so the cache lookup and
	// the stored video use the same URL for the same video.
	link, err := parseVideoLink(targetURL)
	if err != nil {
		return &dto.ExtractResponse{
			Status: dto.StatusRejected,
			Error:  rejectedLinkMessage(err),
		}, nil
	}
	targetURL = link.url

	// Cache check
	video, err := s.videoRepo.GetByVideoURL(ctx, targetURL)
	if err != nil && !errors.Is(err, data.ErrNotFound) {
		return nil, fmt.Errorf("failed to check existing video: %w", err)
	}

	if video != nil && video.TranscriptionText != nil && *video.TranscriptionText != "" {
		return s.handleCachedTranscript(ctx, video, jid, messageID)
	}

	// If Cache miss generate a new extraction ID and construct the ExtractionRequest.
	extractionID := uuid.New().String()
	webhookURL := fmt.Sprintf(
		"%s/api/webhooks/apify?extractionId=%s&platform=%s",
		strings.TrimSuffix(s.baseWebhookURL, "/"),
		extractionID,
		link.platform,
	)
	if jid != "" {
		webhookURL += "&jid=" + url.QueryEscape(jid)
	}
	if messageID != "" {
		webhookURL += "&messageId=" + url.QueryEscape(messageID)
	}
	if viaAgent {
		webhookURL += "&viaAgent=true"
	}

	// Enqueue the job for background processing.
	args := queue.ExtractMediaDTO{
		ExtractionID: extractionID,
		TargetURL:    targetURL,
		WebhookURL:   webhookURL,
	}
	if err := s.apifyRepo.EnqueueExtraction(ctx, args); err != nil {
		return nil, fmt.Errorf("failed to enqueue extraction: %w", err)
	}

	return &dto.ExtractResponse{Status: dto.StatusProcessing, JobID: extractionID}, nil
}

// handleCachedTranscript enqueues a ClaimCheckJob for an already-transcribed
// video, the transcript becomes the text checked against the knowledge
// base, same as a free-text question would be.
func (s *ApifyService) handleCachedTranscript(
	ctx context.Context,
	video *model.Video,
	jid string,
	messageID string,
) (*dto.ExtractResponse, error) {
	extractionID := video.ID.String()

	if err := s.videoRepo.EnqueueClaimCheckJob(ctx, queue.ClaimCheckJob{
		ExtractionID: extractionID,
		Text:         *video.TranscriptionText,
		JID:          jid,
		MessageID:    messageID,
		// The video type is the platform the video came from.
		Platform: video.VideoType,
	}); err != nil {
		return nil, fmt.Errorf("failed to enqueue claim check: %w", err)
	}

	return &dto.ExtractResponse{Status: dto.StatusProcessing, JobID: extractionID}, nil
}

// ProcessWebhook processes the validation logic from the Apify webhook response.
// platform is the platform the run was started for; an empty value means
// TikTok, so webhooks of runs started before this parameter existed still work.
// It returns the datasetID if successful, or an empty string if ignored.
func (s *ApifyService) ProcessWebhook(
	ctx context.Context,
	payload *dto.ApifyWebhookPayload,
	extractionID string,
	jid string,
	messageID string,
	viaAgent bool,
	platform string,
) (string, error) {
	if payload.EventType != apifyEventRunSucceeded ||
		payload.Resource.Status != apifyStatusSucceeded {
		log.Printf(
			"[ApifyWebhook] ignored event=%s status=%s",
			payload.EventType,
			payload.Resource.Status,
		)
		return "", nil
	}

	datasetID := payload.Resource.DefaultDatasetId

	if platform == instagramPlatform {
		return s.processInstagramDataset(ctx, datasetID, extractionID, jid, messageID, viaAgent)
	}

	if platform == facebookPlatform {
		return s.processFacebookDataset(ctx, datasetID, extractionID, jid, messageID, viaAgent)
	}

	// 1. Fetch dataset from Apify
	items, err := s.FetchDataset(ctx, datasetID)
	if err != nil {
		return "", fmt.Errorf("failed to fetch dataset: %w", err)
	}

	// 2. Process and save items to the database
	if err := s.videoService.ProcessAndSaveApifyItems(
		ctx,
		items,
		extractionID,
		jid,
		messageID,
		viaAgent,
	); err != nil {
		return "", fmt.Errorf("failed to save items to database: %w", err)
	}

	return datasetID, nil
}

func (s *ApifyService) processFacebookDataset(
	ctx context.Context,
	datasetID string,
	extractionID string,
	jid string,
	messageID string,
	viaAgent bool,
) (string, error) {
	return processReelDataset(ctx, s, datasetID, extractionID, reelDataset[dto.ApifyFacebookItem]{
		name:  facebookPlatform,
		fetch: s.FetchFacebookDataset,
		save: func(ctx context.Context, items []dto.ApifyFacebookItem) error {
			return s.videoService.ProcessAndSaveFacebookItems(
				ctx, items, extractionID, jid, messageID, viaAgent,
			)
		},
		errNone: ErrNoFacebookVideo,
		noneMsg: internal.MsgFacebookReelUnavailable,
	})
}

// FetchFacebookDataset fetches the Facebook dataset from Apify, limited to
// the fields the bot uses.
func (s *ApifyService) FetchFacebookDataset(
	ctx context.Context,
	datasetID string,
) ([]dto.ApifyFacebookItem, error) {
	var items []dto.ApifyFacebookItem
	query := url.Values{"fields": {facebookDatasetFields}}
	if err := s.fetchDatasetItems(ctx, datasetID, query, &items); err != nil {
		return nil, err
	}
	return items, nil
}

func (s *ApifyService) processInstagramDataset(
	ctx context.Context,
	datasetID string,
	extractionID string,
	jid string,
	messageID string,
	viaAgent bool,
) (string, error) {
	return processReelDataset(ctx, s, datasetID, extractionID, reelDataset[dto.ApifyInstagramItem]{
		name:  instagramPlatform,
		fetch: s.FetchInstagramDataset,
		save: func(ctx context.Context, items []dto.ApifyInstagramItem) error {
			return s.videoService.ProcessAndSaveInstagramItems(
				ctx, items, extractionID, jid, messageID, viaAgent,
			)
		},
		errNone: ErrNoInstagramVideo,
		noneMsg: internal.MsgInstagramReelUnavailable,
	})
}

// FetchDataset fetches the TikTok dataset from Apify using the provided datasetID.
func (s *ApifyService) FetchDataset(
	ctx context.Context,
	datasetID string,
) ([]dto.ApifyTikTokItem, error) {
	var items []dto.ApifyTikTokItem
	if err := s.fetchDatasetItems(ctx, datasetID, nil, &items); err != nil {
		return nil, err
	}
	return items, nil
}

// FetchInstagramDataset fetches the Instagram dataset from Apify, limited to
// the fields the bot uses.
func (s *ApifyService) FetchInstagramDataset(
	ctx context.Context,
	datasetID string,
) ([]dto.ApifyInstagramItem, error) {
	var items []dto.ApifyInstagramItem
	query := url.Values{"fields": {instagramDatasetFields}}
	if err := s.fetchDatasetItems(ctx, datasetID, query, &items); err != nil {
		return nil, err
	}
	return items, nil
}

// fetchDatasetItems reads the items of an Apify dataset into out.
func (s *ApifyService) fetchDatasetItems(
	ctx context.Context,
	datasetID string,
	query url.Values,
	out any,
) error {
	if s.apifyToken == "" {
		return errors.New("apify service: apifyToken is not configured")
	}

	safeDatasetID := url.PathEscape(datasetID)
	reqURL := fmt.Sprintf("https://api.apify.com/v2/datasets/%s/items", safeDatasetID)
	if len(query) > 0 {
		reqURL += "?" + query.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create http request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+s.apifyToken)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to fetch dataset: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("apify API returned status: %d", resp.StatusCode)
	}

	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("failed to decode dataset json: %w", err)
	}

	return nil
}

// processReelDataset fetches and saves the dataset of a finished run. When
// the dataset holds no usable video, the user is told so and the webhook is
// still acknowledged, since Apify retrying it would not change the outcome.
func processReelDataset[T any](
	ctx context.Context,
	s *ApifyService,
	datasetID string,
	extractionID string,
	ds reelDataset[T],
) (string, error) {
	items, err := ds.fetch(ctx, datasetID)
	if err != nil {
		return "", fmt.Errorf("failed to fetch %s dataset: %w", ds.name, err)
	}

	err = ds.save(ctx, items)
	if err != nil {
		if errors.Is(err, ds.errNone) {
			err = fmt.Errorf("dataset %s: %w", datasetID, err)
			internal.NotifyBotFailed(
				ctx,
				s.botClient,
				componentApifyService,
				extractionID,
				err,
				ds.noneMsg,
			)
			return datasetID, nil
		}
		return "", fmt.Errorf("failed to save %s items to database: %w", ds.name, err)
	}

	return datasetID, nil
}
