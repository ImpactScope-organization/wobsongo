package service

import (
	"errors"
	"testing"
)

func TestParseVideoLink(t *testing.T) {
	tests := []struct {
		name         string
		raw          string
		wantPlatform string
		wantURL      string
		wantErr      error
	}{
		{
			name:         "tiktok link is kept as sent",
			raw:          "https://www.tiktok.com/@jane/video/123?lang=en",
			wantPlatform: tiktokPlatform,
			wantURL:      "https://www.tiktok.com/@jane/video/123?lang=en",
		},
		{
			name:         "tiktok short link",
			raw:          "  https://vt.tiktok.com/ZSabc/ ",
			wantPlatform: tiktokPlatform,
			wantURL:      "https://vt.tiktok.com/ZSabc/",
		},
		{
			name:         "instagram reel drops the query",
			raw:          "https://www.instagram.com/reel/DO-ylkEibKb/?jplx=MTF5NWFxd3YxZ216MA==",
			wantPlatform: instagramPlatform,
			wantURL:      "https://www.instagram.com/reel/DO-ylkEibKb/",
		},
		{
			name:         "instagram reel without www and trailing slash",
			raw:          "https://instagram.com/reel/DO-ylkEibKb",
			wantPlatform: instagramPlatform,
			wantURL:      "https://www.instagram.com/reel/DO-ylkEibKb/",
		},
		{
			name:         "instagram reels path",
			raw:          "https://www.instagram.com/reels/DO-ylkEibKb/",
			wantPlatform: instagramPlatform,
			wantURL:      "https://www.instagram.com/reel/DO-ylkEibKb/",
		},
		{
			name:         "instagram reel under a username",
			raw:          "https://www.instagram.com/carmenmair_health/reel/DO-ylkEibKb/",
			wantPlatform: instagramPlatform,
			wantURL:      "https://www.instagram.com/reel/DO-ylkEibKb/",
		},
		{
			name:         "instagram mobile host and uppercase",
			raw:          "HTTPS://M.INSTAGRAM.COM/reel/DO-ylkEibKb/",
			wantPlatform: instagramPlatform,
			wantURL:      "https://www.instagram.com/reel/DO-ylkEibKb/",
		},
		{
			name:         "instagram share link",
			raw:          "https://www.instagram.com/share/reel/BAbc_12/",
			wantPlatform: instagramPlatform,
			wantURL:      "https://www.instagram.com/share/reel/BAbc_12/",
		},
		{
			name:    "instagram post is not a reel",
			raw:     "https://www.instagram.com/p/DO-ylkEibKb/",
			wantErr: ErrNotInstagramReel,
		},
		{
			name:    "instagram profile is not a reel",
			raw:     "https://www.instagram.com/carmenmair_health/",
			wantErr: ErrNotInstagramReel,
		},
		{
			name:    "instagram reels tab of a profile is not a reel",
			raw:     "https://www.instagram.com/carmenmair_health/reels/",
			wantErr: ErrNotInstagramReel,
		},
		{
			name:    "other platform",
			raw:     "https://www.youtube.com/watch?v=abc",
			wantErr: ErrUnsupportedVideoLink,
		},
		{
			name:    "platform name only in the query",
			raw:     "https://example.com/?u=tiktok.com",
			wantErr: ErrUnsupportedVideoLink,
		},
		{
			name:    "not a url",
			raw:     "hello",
			wantErr: ErrUnsupportedVideoLink,
		},
		{
			name:         "instagram share link without trailing slash",
			raw:          "https://instagram.com/share/reel/BAbc_12",
			wantPlatform: instagramPlatform,
			wantURL:      "https://www.instagram.com/share/reel/BAbc_12/",
		},
		{
			name:         "facebook reel drops the query",
			raw:          "https://www.facebook.com/reel/2459817381212319?s=yWDuG2&fs=e",
			wantPlatform: facebookPlatform,
			wantURL:      "https://www.facebook.com/reel/2459817381212319",
		},
		{
			name:         "facebook reel on mobile host",
			raw:          "https://m.facebook.com/reel/2459817381212319/",
			wantPlatform: facebookPlatform,
			wantURL:      "https://www.facebook.com/reel/2459817381212319",
		},
		{
			name:         "facebook share link for a reel",
			raw:          "https://www.facebook.com/share/v/1Q5KFSKiuJ/",
			wantPlatform: facebookPlatform,
			wantURL:      "https://www.facebook.com/share/v/1Q5KFSKiuJ/",
		},
		{
			name:         "facebook share reel link without trailing slash",
			raw:          "https://facebook.com/share/r/1AbC_d/?mibextid=abc",
			wantPlatform: facebookPlatform,
			wantURL:      "https://www.facebook.com/share/r/1AbC_d/",
		},
		{
			name:         "facebook watch link",
			raw:          "https://www.facebook.com/watch/?v=123456789&t=5",
			wantPlatform: facebookPlatform,
			wantURL:      "https://www.facebook.com/watch/?v=123456789",
		},
		{
			name:         "facebook page video",
			raw:          "https://www.facebook.com/somepage/videos/123456789/",
			wantPlatform: facebookPlatform,
			wantURL:      "https://www.facebook.com/watch/?v=123456789",
		},
		{
			name:         "fb.watch short link",
			raw:          "https://fb.watch/abc_DEF1/",
			wantPlatform: facebookPlatform,
			wantURL:      "https://fb.watch/abc_DEF1/",
		},
		{
			name:    "facebook share post is not a video",
			raw:     "https://www.facebook.com/share/p/1AbC_d/",
			wantErr: ErrNotFacebookVideo,
		},
		{
			name:    "facebook page is not a video",
			raw:     "https://www.facebook.com/nike",
			wantErr: ErrNotFacebookVideo,
		},
		{
			name:    "facebook watch without a video id",
			raw:     "https://www.facebook.com/watch/",
			wantErr: ErrNotFacebookVideo,
		},
		{
			name:    "facebook name only in the host suffix",
			raw:     "https://notfacebook.com/reel/123",
			wantErr: ErrUnsupportedVideoLink,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseVideoLink(tt.raw)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("parseVideoLink(%q) error = %v, want %v", tt.raw, err, tt.wantErr)
			}
			if tt.wantErr != nil {
				return
			}
			if got.platform != tt.wantPlatform || got.url != tt.wantURL {
				t.Errorf(
					"parseVideoLink(%q) = {%s %s}, want {%s %s}",
					tt.raw, got.platform, got.url, tt.wantPlatform, tt.wantURL,
				)
			}
		})
	}
}
