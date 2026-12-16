package instagram

import (
	"encoding/json"
	"strings"
	"testing"
)

// embedPage wraps a shortcode_media payload the way the embed page does:
// JSON with escaped slashes, quoted into the contextJSON string literal.
func embedPage(t *testing.T, media string) []byte {
	t.Helper()
	ctx := `{"context":{"type":"captioned"},"gql_data":{"shortcode_media":` + media + `}}`
	ctx = strings.ReplaceAll(ctx, "/", `\/`)
	quoted, err := json.Marshal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(`<script>window.__additionalDataLoaded('extra',{"shortcode":"X","contextJSON":` + string(quoted) + `});</script>`)
}

func TestParseEmbedVideo(t *testing.T) {
	page := embedPage(t, `{"__typename":"XDTGraphVideo","is_video":true,
		"display_url":"https://cdn/thumb.jpg","video_url":"https://cdn/v.mp4?a=1&b=2",
		"dimensions":{"width":720,"height":1280},"video_view_count":42,
		"owner":{"username":"alice","full_name":"Alice \"A\"","is_verified":true},
		"edge_liked_by":{"count":7},
		"edge_media_to_caption":{"edges":[{"node":{"text":"line1\nline2 é"}}]}}`)

	item, err := parseEmbed(page)
	if err != nil {
		t.Fatal(err)
	}
	out, err := createOutputData(item)
	if err != nil {
		t.Fatal(err)
	}
	md := out.MediaDetails[0]
	if md.Type != "video" || md.URL != "https://cdn/v.mp4?a=1&b=2" || *md.Thumbnail != "https://cdn/thumb.jpg" {
		t.Errorf("unexpected media %+v", md)
	}
	if md.Dimensions.Width != 720 || *md.VideoViewCount != 42 {
		t.Errorf("unexpected dims/views %+v", md)
	}
	if out.PostInfo.OwnerUsername != "alice" || out.PostInfo.OwnerFullname != `Alice "A"` || out.PostInfo.Likes != 7 {
		t.Errorf("unexpected post info %+v", out.PostInfo)
	}
	if out.PostInfo.Caption != "line1\nline2 é" {
		t.Errorf("caption = %q", out.PostInfo.Caption)
	}
}

func TestParseEmbedSidecar(t *testing.T) {
	page := embedPage(t, `{"__typename":"GraphSidecar","display_url":"https://cdn/cover.jpg",
		"owner":{"username":"bob"},"edge_media_preview_like":{"count":3},
		"edge_sidecar_to_children":{"edges":[
			{"node":{"__typename":"GraphImage","display_url":"https://cdn/1.jpg","dimensions":{"width":1080,"height":1080}}},
			{"node":{"__typename":"GraphVideo","is_video":true,"display_url":"https://cdn/2.jpg","video_url":"https://cdn/2.mp4"}}
		]}}`)

	item, err := parseEmbed(page)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := createOutputData(item)
	if out.ResultsNumber != 2 || out.URLList[0] != "https://cdn/1.jpg" || out.URLList[1] != "https://cdn/2.mp4" {
		t.Errorf("unexpected urls %v", out.URLList)
	}
	if out.MediaDetails[1].Type != "video" || out.PostInfo.Likes != 3 {
		t.Errorf("unexpected output %+v", out)
	}
}

func TestParseEmbedMissingVideoURL(t *testing.T) {
	page := embedPage(t, `{"__typename":"GraphVideo","is_video":true,"display_url":"https://cdn/t.jpg"}`)
	if _, err := parseEmbed(page); err == nil {
		t.Error("expected error so GraphQL fallback runs")
	}
}

func TestParseEmbedImageHTML(t *testing.T) {
	page := []byte(`<div class="Embed" data-media-type="GraphImage">
		<img class="EmbeddedMediaImage" alt="x" src="https://cdn/img.jpg?a=1&amp;b=2" />
		<div class="Caption"><a class="CaptionUsername" href="x" data-log-event="captionProfileClick" target="_blank">carol</a>
		<br />hello<br />world &amp; more<div class="CaptionComments"></div></div></div>`)

	item, err := parseEmbed(page)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := createOutputData(item)
	if out.URLList[0] != "https://cdn/img.jpg?a=1&b=2" || out.MediaDetails[0].Type != "image" {
		t.Errorf("unexpected media %+v", out.MediaDetails)
	}
	if out.PostInfo.OwnerUsername != "carol" || out.PostInfo.Caption != "hello\nworld & more" {
		t.Errorf("unexpected post info %+v", out.PostInfo)
	}
}

func TestParseEmbedNoData(t *testing.T) {
	if _, err := parseEmbed([]byte(`<html><title>Instagram</title></html>`)); err == nil {
		t.Error("expected error for logged-out shell")
	}
}
