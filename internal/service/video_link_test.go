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
