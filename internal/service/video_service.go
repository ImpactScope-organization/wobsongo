package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/google/uuid"
	"github.com/impactscope-organization/wobsongo/internal/data"
	"github.com/impactscope-organization/wobsongo/internal/dto"
	"github.com/impactscope-organization/wobsongo/internal/model"
	"github.com/impactscope-organization/wobsongo/internal/queue"
	"github.com/jackc/pgx/v5/pgtype"
)

// ErrNoInstagramVideo is returned when an Instagram dataset holds no Reel
// that can be transcribed (deleted, private or not a video).
var ErrNoInstagramVideo = errors.New("no usable instagram reel in dataset")

// ErrNoFacebookVideo is returned when a Facebook dataset holds no Reel that
// can be transcribed (deleted, private or not a video).
var ErrNoFacebookVideo = errors.New("no usable facebook reel in dataset")

type VideoService struct {
	videoRepo data.VideoRepoer
}

// reelSource holds what differs between platforms when saving the items of an
// Apify dataset.
type reelSource[T any] struct {
	// name is the platform name used in logs.
	name string

	// errNone is returned when no item was usable.
	errNone error

	// toVideo converts an item into a video record and the media URL to
	// transcribe.
	toVideo func(*T) (*model.Video, string, error)

	// itemID identifies an item in logs.
	itemID func(*T) string
}

func NewVideoService(
	videoRepo data.VideoRepoer,
) *VideoService {
	return &VideoService{
		videoRepo: videoRepo,
	}
}

// ProcessAndSaveApifyItems processes a list of Apify TikTok items and saves their metadata to the database.
func (s *VideoService) ProcessAndSaveApifyItems(
	ctx context.Context,
	items []dto.ApifyTikTokItem,
	extractionID string,
	jid string,
	messageID string,
	viaAgent bool,
) error {
	var errs []error

	for i := range items {
		item := &items[i]

		extractedHashtags := []string{}
		for _, ht := range item.Hashtags {
			if ht.Name != "" {
				extractedHashtags = append(extractedHashtags, ht.Name)
			}
		}

		videoData := &model.Video{
			VideoURL:         item.SubmittedVideoURL,
			AuthorUsername:   item.AuthorMetadata.Name,
			AuthorProfileURL: item.AuthorMetadata.ProfileURL,
			Caption:          item.Text,
			PlayCount:        item.PlayCount,
			LikeCount:        item.DiggCount,
			ThumbnailURL:     item.VideoMetadata.CoverUrl,
			LocationCreated:  item.LocationCreated,
			VideoCreatedAt:   item.CreateTimeISO,
			VideoType:        tiktokPlatform,
			Hashtags:         extractedHashtags,
		}

		// Enqueue a transcription job only if a media download URL is available.
		var job *queue.TranscriptionJob
		if len(item.MediaUrls) > 0 {
			job = &queue.TranscriptionJob{
				ExtractionID: extractionID,
				DownloadURL:  item.MediaUrls[0],
				Jid:          jid,
				MessageID:    messageID,
				ViaAgent:     viaAgent,
				Platform:     model.ClaimPlatformTikTok,
			}
		}

		if err := s.saveVideo(ctx, videoData, job); err != nil {
			log.Printf("Transaction failed for video %s: %v", item.SubmittedVideoURL, err)
			errs = append(errs, fmt.Errorf("video %s: %w", item.SubmittedVideoURL, err))
			continue
		}

		log.Printf(
			"Successfully saved metadata and enqueued job to DB. UUID: %s | URL: %s",
			videoData.ID,
			videoData.VideoURL,
		)
	}

	return errors.Join(errs...)
}

// ProcessAndSaveInstagramItems saves the Reels of an Apify Instagram dataset
// and enqueues their transcription. Items that are not a transcribable Reel
// are skipped; ErrNoInstagramVideo is returned when none was usable.
func (s *VideoService) ProcessAndSaveInstagramItems(
	ctx context.Context,
	items []dto.ApifyInstagramItem,
	extractionID string,
	jid string,
	messageID string,
	viaAgent bool,
) error {
	return saveReelItems(ctx, s, items, reelSource[dto.ApifyInstagramItem]{
		name:    instagramPlatform,
		errNone: ErrNoInstagramVideo,
		toVideo: instagramItemToVideo,
		itemID:  func(item *dto.ApifyInstagramItem) string { return item.ShortCode },
	}, &queue.TranscriptionJob{
		ExtractionID: extractionID,
		Jid:          jid,
		MessageID:    messageID,
		ViaAgent:     viaAgent,
		Platform:     model.ClaimPlatformInstagram,
	})
}

// instagramItemToVideo converts an Apify Instagram item into a video record
// and the media URL to transcribe. It fails for items that are not a Reel
// with media.
func instagramItemToVideo(item *dto.ApifyInstagramItem) (*model.Video, string, error) {
	if item.Type != "Video" {
		return nil, "", fmt.Errorf("item type %q is not a video", item.Type)
	}
	if item.OwnerUsername == "" {
		return nil, "", errors.New("item has no owner username")
	}

	// The audio-only track is enough for transcription and lighter to fetch.
	mediaURL := item.AudioURL
	if mediaURL == "" {
		mediaURL = item.VideoURL
	}
	if mediaURL == "" {
		return nil, "", errors.New("item has no audio or video url")
	}

	// InputURL is the canonical URL sent to the actor, so it matches the
	// cache lookup in ApifyService.TriggerExtraction.
	videoURL := item.InputURL
	if videoURL == "" {
		return nil, "", errors.New("item has no input url")
	}

	return &model.Video{
		VideoURL:         videoURL,
		AuthorUsername:   item.OwnerUsername,
		AuthorProfileURL: "https://www.instagram.com/" + item.OwnerUsername + "/",
		Caption:          item.Caption,
		PlayCount:        max(item.VideoPlayCount, 0),
		LikeCount:        max(item.LikesCount, 0), // -1 when likes are hidden
		// The cover link expires after a few days.
		ThumbnailURL:   item.DisplayURL,
		VideoCreatedAt: item.Timestamp,
		VideoType:      instagramPlatform,
		Hashtags:       item.Hashtags,
	}, mediaURL, nil
}

// ProcessAndSaveFacebookItems saves the Reels of an Apify Facebook dataset
// and enqueues their transcription. Items that are not a transcribable Reel
// are skipped; ErrNoFacebookVideo is returned when none was usable.
func (s *VideoService) ProcessAndSaveFacebookItems(
	ctx context.Context,
	items []dto.ApifyFacebookItem,
	extractionID string,
	jid string,
	messageID string,
	viaAgent bool,
) error {
	return saveReelItems(ctx, s, items, reelSource[dto.ApifyFacebookItem]{
		name:    facebookPlatform,
		errNone: ErrNoFacebookVideo,
		toVideo: facebookItemToVideo,
		itemID:  func(item *dto.ApifyFacebookItem) string { return item.Reel.VideoID },
	}, &queue.TranscriptionJob{
		ExtractionID: extractionID,
		Jid:          jid,
		MessageID:    messageID,
		ViaAgent:     viaAgent,
		Platform:     model.ClaimPlatformFacebook,
	})
}

// saveReelItems saves every usable item and enqueues its transcription.
// jobTemplate carries the fields shared by all jobs; DownloadURL is filled in
// per item.
func saveReelItems[T any](
	ctx context.Context,
	s *VideoService,
	items []T,
	src reelSource[T],
	jobTemplate *queue.TranscriptionJob,
) error {
	var errs []error
	saved := 0

	for i := range items {
		item := &items[i]

		videoData, mediaURL, err := src.toVideo(item)
		if err != nil {
			log.Printf("Skipping %s item %q: %v", src.name, src.itemID(item), err)
			continue
		}

		job := *jobTemplate
		job.DownloadURL = mediaURL

		if err := s.saveVideo(ctx, videoData, &job); err != nil {
			log.Printf("Transaction failed for video %s: %v", videoData.VideoURL, err)
			errs = append(errs, fmt.Errorf("video %s: %w", videoData.VideoURL, err))
			continue
		}
		saved++

		log.Printf(
			"Successfully saved %s reel and enqueued job. UUID: %s | URL: %s",
			src.name,
			videoData.ID,
			videoData.VideoURL,
		)
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	if saved == 0 {
		return src.errNone
	}
	return nil
}

// facebookItemToVideo converts an Apify Facebook item into a video record and
// the media URL to transcribe. It fails for items without media.
func facebookItemToVideo(item *dto.ApifyFacebookItem) (*model.Video, string, error) {
	mediaURL := item.Enrich.Video.SDURL
	if mediaURL == "" {
		mediaURL = item.Reel.VideoURL
	}
	if mediaURL == "" {
		mediaURL = item.Enrich.Video.HDURL
	}
	if mediaURL == "" {
		return nil, "", errors.New("item has no video url")
	}

	if item.Reel.Author.Name == "" {
		return nil, "", errors.New("item has no author name")
	}

	videoURL := item.Metadata.SourceURL
	if videoURL == "" {
		videoURL = item.Reel.URL
	}
	if videoURL == "" {
		return nil, "", errors.New("item has no url")
	}

	return &model.Video{
		VideoURL:         videoURL,
		AuthorUsername:   item.Reel.Author.Name,
		AuthorProfileURL: item.Reel.Author.URL,
		Caption:          strings.TrimSuffix(strings.TrimSpace(item.Reel.Description), ".mp4"),
		PlayCount:        max(item.Reel.ViewCount, 0),
		LikeCount:        max(item.Enrich.LikeCount, 0),
		ThumbnailURL:     item.Reel.Thumbnail,
		VideoCreatedAt:   item.Reel.CreationTime,
		VideoType:        facebookPlatform,
		Hashtags:         facebookHashtags(item.Derived.Hashtags),
	}, mediaURL, nil
}

// facebookHashtags drops the leading "#" so hashtags look like the ones of the
// other platforms.
func facebookHashtags(tags []string) []string {
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		tag = strings.TrimPrefix(strings.TrimSpace(tag), "#")
		if tag != "" {
			out = append(out, tag)
		}
	}
	return out
}

// saveVideo stores the video and, when a job is given, enqueues its
// transcription in the same transaction.
func (s *VideoService) saveVideo(
	ctx context.Context,
	video *model.Video,
	job *queue.TranscriptionJob,
) error {
	return s.videoRepo.WithTx(ctx, func(txRepo data.VideoRepoer) error {
		if err := txRepo.CreateVideos(ctx, video); err != nil {
			return fmt.Errorf("failed to save video: %w", err)
		}

		if job == nil {
			return nil
		}

		job.VideoID = video.ID
		if err := txRepo.EnqueueTranscriptionJob(ctx, *job); err != nil {
			return fmt.Errorf("failed to enqueue transcription job: %w", err)
		}

		return nil
	})
}

// UpdateVideoTranscription updates the transcription text for a video by its ID.
func (s *VideoService) UpdateVideoTranscription(
	ctx context.Context,
	text pgtype.Text,
	id uuid.UUID,
) error {
	return s.videoRepo.UpdateVideoTranscription(ctx, text, id)
}

// EnqueueClaimCheckJob queues a claim-check job for an already-transcribed video.
func (s *VideoService) EnqueueClaimCheckJob(
	ctx context.Context,
	payload queue.ClaimCheckJob,
) error {
	if err := s.videoRepo.EnqueueClaimCheckJob(ctx, payload); err != nil {
		return fmt.Errorf("failed to enqueue claim check job: %w", err)
	}
	return nil
}
