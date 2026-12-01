package dto

import (
	"time"
)

type ApifyHashtag struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Title string `json:"title"`
}

// ApifyTikTokItem represents the structure of a TikTok metadata item as returned by the Apify API.
type ApifyTikTokItem struct {
	// Text is the caption of the TikTok video.
	Text string `json:"text"`

	// CreateTimeISO is the timestamp when the video was created.
	CreateTimeISO time.Time `json:"createTimeISO" validate:"required"`

	// LocationCreated is the location where the video was created.
	LocationCreated string `json:"locationCreated"`

	// PlayCount is the number of times the video has been played.
	PlayCount int64 `json:"playCount" validate:"min=0"`

	// DiggCount is the number of likes the video has received.
	DiggCount int64 `json:"diggCount" validate:"min=0"`

	// SubmittedVideoURL is the URL of the submitted video.
	SubmittedVideoURL string `json:"submittedVideoUrl" validate:"required,url"`

	// MediaUrls is a list of media URLs associated with the video, which must contain at least one valid URL.
	MediaUrls []string `json:"mediaUrls" validate:"required,min=1,dive,url"`

	// AuthorMetadata contains metadata about the author of the video.
	AuthorMetadata AuthorMetadata `json:"authorMeta" validate:"required"`

	// VideoMetadata contains metadata about the video itself.
	VideoMetadata VideoMetadata `json:"videoMeta" validate:"required"`

	// Hashtags contains the list of hashtags extracted from the video.
	Hashtags []ApifyHashtag `json:"hashtags"`
}

// AuthorMetadata represents metadata about the author of a TikTok video.
type AuthorMetadata struct {
	// Name is the username of the content creator.
	Name string `json:"name" validate:"required"`

	// ProfileURL is the URL to the content creator's profile.
	ProfileURL string `json:"profileUrl" validate:"required,url"`
}

// VideoMetadata represents metadata about a TikTok video.
type VideoMetadata struct {
	// CoverUrl is the URL to the cover image of the video.
	CoverUrl string `json:"coverUrl" validate:"required,url"`
}

// ApifyInstagramItem represents the structure of an Instagram Reel metadata item
// as returned by the Apify Instagram Scraper API.
type ApifyInstagramItem struct {
	// InputURL is the original Instagram Reel URL submitted to the Apify actor.
	InputURL string `json:"inputUrl"`

	// ID is the unique identifier of the Instagram media item.
	ID string `json:"id"`

	// ShortCode is the shortcode used to identify the Instagram post.
	ShortCode string `json:"shortCode"`

	// Type indicates the type of Instagram media, such as "Video".
	Type string `json:"type"`

	// ProductType indicates the Instagram product type, such as "clips" for Reels.
	ProductType string `json:"productType"`

	// Caption is the text caption associated with the Instagram Reel.
	Caption string `json:"caption"`

	// Hashtags contains the list of hashtags extracted from the Reel caption.
	Hashtags []string `json:"hashtags"`

	// LikesCount is the number of likes received by the Reel.
	// A value of -1 indicates that the creator has hidden the like count.
	LikesCount int64 `json:"likesCount"`

	// VideoPlayCount is the number of times the Reel has been played.
	VideoPlayCount int64 `json:"videoPlayCount"`

	// Timestamp is the date and time when the Instagram media was published.
	Timestamp time.Time `json:"timestamp"`

	// DisplayURL is the URL of the image used as the Reel's display or preview image.
	// The URL is a signed CDN link that may expire after a few days.
	DisplayURL string `json:"displayUrl"`

	// VideoURL is the URL of the Instagram Reel video file.
	// The URL is a signed CDN link that may expire after a few days.
	VideoURL string `json:"videoUrl"`

	// AudioURL is the URL of the audio associated with the Instagram Reel.
	// The URL is a signed CDN link that may expire after a few days.
	AudioURL string `json:"audioUrl"`

	// OwnerUsername is the Instagram username of the content creator.
	OwnerUsername string `json:"ownerUsername"`

	// OwnerFullName is the full name of the Instagram account owner.
	OwnerFullName string `json:"ownerFullName"`
}
