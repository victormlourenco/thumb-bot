package instagram

import (
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
)

// The embed page is served to logged-out clients and inlines the post as a
// legacy shortcode_media payload, so it works where GraphQL demands a login.

var (
	gqlDataPattern   = regexp.MustCompile(`\\"gql_data\\":([\s\S]*)\}"\}`)
	mediaTypePattern = regexp.MustCompile(`data-media-type="([^"]*)"`)
	embedImgPattern  = regexp.MustCompile(`(?s)class="(?:EmbeddedMediaImage|Content)[^"]*".*?src="([^"]+)"`)
	embedCapPattern  = regexp.MustCompile(`(?s)class="Caption".*?class="CaptionUsername"[^>]*>(.*?)</a>(.*?)<div`)
	htmlTagPattern   = regexp.MustCompile(`<[^>]*>`)
)

type embedContext struct {
	ShortcodeMedia *shortcodeMedia `json:"shortcode_media"`
}

type shortcodeMedia struct {
	Typename       string     `json:"__typename"` // GraphImage | GraphVideo | GraphSidecar (optionally XDT-prefixed)
	IsVideo        bool       `json:"is_video"`
	DisplayURL     string     `json:"display_url"`
	VideoURL       string     `json:"video_url"`
	Dimensions     Dimensions `json:"dimensions"`
	VideoViewCount *int       `json:"video_view_count"`
	VideoPlayCount *int       `json:"video_play_count"`
	IsAd           bool       `json:"is_ad"`
	Owner          mediaUser  `json:"owner"`
	PreviewLike    struct {
		Count int `json:"count"`
	} `json:"edge_media_preview_like"`
	LikedBy struct {
		Count int `json:"count"`
	} `json:"edge_liked_by"`
	Caption struct {
		Edges []struct {
			Node mediaCaption `json:"node"`
		} `json:"edges"`
	} `json:"edge_media_to_caption"`
	Children struct {
		Edges []struct {
			Node shortcodeMedia `json:"node"`
		} `json:"edges"`
	} `json:"edge_sidecar_to_children"`
}

func embedRequest(client *http.Client, shortcode string) (*mediaItem, error) {
	req, err := http.NewRequest(http.MethodGet, "https://www.instagram.com/p/"+shortcode+"/embed/captioned/", nil)
	if err != nil {
		return nil, err
	}
	setBrowserHeaders(req)
	req.Header.Set("Sec-Fetch-Dest", "iframe")
	req.Header.Set("Sec-Fetch-Site", "cross-site")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errors.New("embed request failed: " + resp.Status)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return parseEmbed(body)
}

func parseEmbed(body []byte) (*mediaItem, error) {
	if m := gqlDataPattern.FindSubmatch(body); m != nil {
		// gql_data sits inside a JS string literal, so unquote it once before parsing.
		var raw string
		if err := json.Unmarshal([]byte(`"`+string(m[1])+`"`), &raw); err != nil {
			return nil, wrapErr("failed to unquote embed gql_data", err)
		}
		var ctx embedContext
		if err := json.Unmarshal([]byte(raw), &ctx); err != nil {
			return nil, wrapErr("failed to parse embed gql_data", err)
		}
		if ctx.ShortcodeMedia == nil {
			return nil, errors.New("embed gql_data has no shortcode_media")
		}
		item := ctx.ShortcodeMedia.toMediaItem()
		if hasMissingVideo(item) {
			return nil, errors.New("embed is missing video urls")
		}
		return item, nil
	}

	// Photo posts sometimes ship only rendered HTML without gql_data.
	if m := mediaTypePattern.FindSubmatch(body); m != nil && string(m[1]) == "GraphImage" {
		img := embedImgPattern.FindSubmatch(body)
		if img == nil {
			return nil, errors.New("embed image not found")
		}
		item := &mediaItem{
			MediaType:      1,
			ImageVersions2: &imageVersions{Candidates: []mediaVersion{{URL: html.UnescapeString(string(img[1]))}}},
		}
		if c := embedCapPattern.FindSubmatch(body); c != nil {
			item.User.Username = strings.TrimSpace(stripTags(string(c[1])))
			text := strings.ReplaceAll(string(c[2]), "<br />", "\n")
			item.Caption = &mediaCaption{Text: strings.TrimSpace(stripTags(text))}
		}
		return item, nil
	}

	return nil, errors.New("embed has no post data")
}

func (s *shortcodeMedia) toMediaItem() *mediaItem {
	item := &mediaItem{
		OriginalWidth:     s.Dimensions.Width,
		OriginalHeight:    s.Dimensions.Height,
		LikeCount:         s.PreviewLike.Count,
		ViewCount:         s.VideoViewCount,
		PlayCount:         s.VideoPlayCount,
		IsPaidPartnership: s.IsAd,
		User:              s.Owner,
	}
	if item.LikeCount == 0 {
		item.LikeCount = s.LikedBy.Count
	}
	if len(s.Caption.Edges) > 0 {
		item.Caption = &mediaCaption{Text: s.Caption.Edges[0].Node.Text}
	}
	if s.DisplayURL != "" {
		item.ImageVersions2 = &imageVersions{Candidates: []mediaVersion{{
			URL: s.DisplayURL, Width: s.Dimensions.Width, Height: s.Dimensions.Height,
		}}}
	}

	switch {
	case strings.HasSuffix(s.Typename, "GraphSidecar") && len(s.Children.Edges) > 0:
		item.MediaType = 8
		for i := range s.Children.Edges {
			item.CarouselMedia = append(item.CarouselMedia, *s.Children.Edges[i].Node.toMediaItem())
		}
	case s.IsVideo || strings.HasSuffix(s.Typename, "GraphVideo"):
		item.MediaType = 2
		if s.VideoURL != "" {
			item.VideoVersions = []mediaVersion{{
				URL: s.VideoURL, Width: s.Dimensions.Width, Height: s.Dimensions.Height,
			}}
		}
	default:
		item.MediaType = 1
	}
	return item
}

// hasMissingVideo reports videos the embed exposed only as a thumbnail; GraphQL
// may still return the full post.
func hasMissingVideo(item *mediaItem) bool {
	if item.MediaType == 2 && len(item.VideoVersions) == 0 {
		return true
	}
	for i := range item.CarouselMedia {
		if hasMissingVideo(&item.CarouselMedia[i]) {
			return true
		}
	}
	return false
}

func stripTags(s string) string {
	return html.UnescapeString(htmlTagPattern.ReplaceAllString(s, ""))
}
