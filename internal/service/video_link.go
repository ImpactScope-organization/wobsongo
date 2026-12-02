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

	// ErrNotFacebookVideo is returned when a Facebook link does not point to
	// a Reel or a video.
	ErrNotFacebookVideo = errors.New("facebook link is not a video")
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

	// facebookReelPathRegex matches /reel/<numeric id>.
	facebookReelPathRegex = regexp.MustCompile(`^/reel/(\d+)/?$`)

	// facebookSharePathRegex matches the links of the app's share button for
	// a Reel (/share/r/<code>) or a video (/share/v/<code>). /share/p/ links
	// point to posts and are not matched.
	facebookSharePathRegex = regexp.MustCompile(`^/share/([rv])/([A-Za-z0-9_-]+)/?$`)

	// facebookVideoPathRegex matches /videos/<id> and /<page>/videos/<id>.
	facebookVideoPathRegex = regexp.MustCompile(`^/(?:[A-Za-z0-9.\-]+/)?videos/(\d+)/?$`)

	// facebookShortPathRegex matches the code of a fb.watch short link.
	facebookShortPathRegex = regexp.MustCompile(`^/([A-Za-z0-9_-]+)/?$`)

	// facebookNumericIDRegex matches a Facebook video id.
	facebookNumericIDRegex = regexp.MustCompile(`^\d+$`)
)

// videoLink is a supported video link, recognized by parseVideoLink.
type videoLink struct {
	// platform is tiktokPlatform, instagramPlatform or facebookPlatform.
	platform string

	// url is the link to process. TikTok links are kept as sent, Instagram
	// and Facebook links are rewritten to their canonical form so the same
	// video always maps to the same URL.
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
	case host == "fb.watch" || host == "facebook.com" || strings.HasSuffix(host, ".facebook.com"):
		return parseFacebookLink(host, u)
	default:
		return videoLink{}, ErrUnsupportedVideoLink
	}
}

func parseInstagramLink(u *url.URL) (videoLink, error) {
	if m := instagramSharePathRegex.FindStringSubmatch(u.Path); m != nil {
		return videoLink{
			platform: instagramPlatform,
			url:      "https://www.instagram.com/share/reel/" + m[1] + "/",
		}, nil
	}

	if m := instagramReelPathRegex.FindStringSubmatch(u.Path); m != nil {
		return videoLink{
			platform: instagramPlatform,
			url:      "https://www.instagram.com/reel/" + m[1] + "/",
		}, nil
	}

	return videoLink{}, ErrNotInstagramReel
}

// parseFacebookLink accepts Reel, watch, video, share and fb.watch links and
// rewrites them to a canonical form. The Apify actor resolves share and short
// links itself, so those only get their query and fragment dropped.
func parseFacebookLink(host string, u *url.URL) (videoLink, error) {
	if host == "fb.watch" {
		if m := facebookShortPathRegex.FindStringSubmatch(u.Path); m != nil {
			return videoLink{
				platform: facebookPlatform,
				url:      "https://fb.watch/" + m[1] + "/",
			}, nil
		}
		return videoLink{}, ErrNotFacebookVideo
	}

	if m := facebookSharePathRegex.FindStringSubmatch(u.Path); m != nil {
		return videoLink{
			platform: facebookPlatform,
			url:      "https://www.facebook.com/share/" + m[1] + "/" + m[2] + "/",
		}, nil
	}

	if m := facebookReelPathRegex.FindStringSubmatch(u.Path); m != nil {
		return videoLink{
			platform: facebookPlatform,
			url:      "https://www.facebook.com/reel/" + m[1],
		}, nil
	}

	if strings.TrimSuffix(u.Path, "/") == "/watch" {
		if id := u.Query().Get("v"); facebookNumericIDRegex.MatchString(id) {
			return videoLink{
				platform: facebookPlatform,
				url:      "https://www.facebook.com/watch/?v=" + id,
			}, nil
		}
		return videoLink{}, ErrNotFacebookVideo
	}

	if m := facebookVideoPathRegex.FindStringSubmatch(u.Path); m != nil {
		return videoLink{
			platform: facebookPlatform,
			url:      "https://www.facebook.com/watch/?v=" + m[1],
		}, nil
	}

	return videoLink{}, ErrNotFacebookVideo
}
