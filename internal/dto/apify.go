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

// ApifyFacebookItem represents one row of the main dataset of the Apify
// unseenuser/fb-reels actor.
type ApifyFacebookItem struct {
	Reel     ApifyFacebookReel     `json:"reel"`
	Enrich   ApifyFacebookEnrich   `json:"enrich"`
	Metadata ApifyFacebookMetadata `json:"_metadata"`
	Derived  ApifyFacebookDerived  `json:"derived"`
}

// ApifyFacebookReel represents the basic metadata of a Facebook Reel.
type ApifyFacebookReel struct {
	// PostID is the unique identifier of the Facebook post.
	PostID string `json:"post_id"`

	// VideoID is the unique identifier of the Reel video.
	VideoID string `json:"video_id"`

	// URL is the URL of the Facebook Reel.
	URL string `json:"url"`

	// CreationTime is the date and time when the Reel was created.
	CreationTime time.Time `json:"creation_time"`

	// Description is the caption or description of the Reel.
	Description string `json:"description"`

	// ViewCount is the total number of times the Reel has been viewed.
	ViewCount int64 `json:"view_count"`

	// Thumbnail is the URL of the Reel's thumbnail image.
	Thumbnail string `json:"thumbnail"`

	// VideoURL is the URL of the Reel video file.
	VideoURL string `json:"video_url"`

	// Author contains metadata about the page or profile that published the Reel.
	Author ApifyFacebookAuthor `json:"author"`
}

// ApifyFacebookAuthor represents the Facebook page or profile that published a Reel.
type ApifyFacebookAuthor struct {
	// ID is the unique identifier of the Facebook page or profile.
	ID string `json:"id"`

	// Name is the name of the Facebook page or profile.
	Name string `json:"name"`

	// URL is the URL of the Facebook page or profile.
	URL string `json:"url"`
}

// ApifyFacebookEnrich contains additional Reel details populated when the
// Apify actor runs with enrichReelDetails enabled.
type ApifyFacebookEnrich struct {
	// LikeCount is the total number of likes received by the Reel.
	LikeCount int64 `json:"like_count"`

	// Video contains additional video metadata and media URLs.
	Video ApifyFacebookVideo `json:"video"`
}

// ApifyFacebookVideo contains direct video URLs returned by the Apify actor.
// These are signed CDN links that may expire after a certain period.
type ApifyFacebookVideo struct {
	// SDURL is the URL of the standard-definition video.
	SDURL string `json:"sd_url"`

	// HDURL is the URL of the high-definition video.
	HDURL string `json:"hd_url"`
}

// ApifyFacebookMetadata contains metadata about the Apify actor run.
type ApifyFacebookMetadata struct {
	// SourceURL is the original URL submitted to the Apify actor.
	SourceURL string `json:"source_url"`
}

// ApifyFacebookDerived contains data derived from the Facebook Reel.
type ApifyFacebookDerived struct {
	// Hashtags contains the hashtags extracted from the Reel.
	Hashtags []string `json:"hashtags"`
}
