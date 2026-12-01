package service

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

var (
	// ErrUnsupportedVideoLink is returned when a link does not belong to a
	// platform the bot can process.
	ErrUnsupportedVideoLink = errors.New("unsupported video link")

	// ErrNotInstagramReel is returned when an Instagram link does not point
	// to a Reel.
	ErrNotInstagramReel = errors.New("instagram link is not a reel")
)

var (
	// instagramReelPathRegex matches /reel/<code>, /reels/<code> and the
	// same paths under a username.
	instagramReelPathRegex = regexp.MustCompile(
		`^/(?:[A-Za-z0-9._]+/)?(?:reel|reels)/([A-Za-z0-9_-]+)/?$`,
	)

	// instagramSharePathRegex matches the links of the app's share button;
	// Apify resolves them to the Reel.
	instagramSharePathRegex = regexp.MustCompile(`^/share/reel/([A-Za-z0-9_-]+)/?$`)
)

// videoLink is a supported video link, recognized by parseVideoLink.
type videoLink struct {
	// platform is tiktokPlatform or instagramPlatform.
	platform string

	// url is the link to process. TikTok links are kept as sent, Instagram
	// Reel links are rewritten to their canonical form so the same video
	// always maps to the same URL.
	url string
}

// parseVideoLink recognizes the platform of a video link and normalizes it.
func parseVideoLink(raw string) (videoLink, error) {
	raw = strings.TrimSpace(raw)

	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return videoLink{}, ErrUnsupportedVideoLink
	}

	host := strings.ToLower(u.Hostname())
	switch {
	case host == "tiktok.com" || strings.HasSuffix(host, ".tiktok.com"):
		return videoLink{platform: tiktokPlatform, url: raw}, nil
	case host == "instagram.com" || strings.HasSuffix(host, ".instagram.com"):
		return parseInstagramLink(u)
	default:
		return videoLink{}, ErrUnsupportedVideoLink
	}
}

func parseInstagramLink(u *url.URL) (videoLink, error) {
	if m := instagramReelPathRegex.FindStringSubmatch(u.Path); m != nil {
		return videoLink{
			platform: instagramPlatform,
			url:      "https://www.instagram.com/reel/" + m[1] + "/",
		}, nil
	}

	if m := instagramSharePathRegex.FindStringSubmatch(u.Path); m != nil {
		return videoLink{
			platform: instagramPlatform,
			url:      "https://www.instagram.com/share/reel/" + m[1] + "/",
		}, nil
	}

	return videoLink{}, ErrNotInstagramReel
}
