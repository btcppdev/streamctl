package handlers

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"streamctl/internal/btcppclient"
	"streamctl/internal/db"
)

func TestAudioEditorRendersSavedSourceCues(t *testing.T) {
	database := productionHandlerTestDB(t)
	source := "atx22/recordings/raw/advent-day-01.mp4"
	if err := database.ReplaceProductionCuts("atx22", "advent-01", []db.ProductionCut{{Source: source, SourceType: "video", InMS: 0, OutMS: 1577281, AdBreaks: []int64{582450, 954980}}}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: database, funcs: template.FuncMap{}, BTCPP: productionCandidatesStub{conferences: []btcppclient.Conference{{Tag: "atx22", Description: "Austin 2022"}}, candidates: []btcppclient.Candidate{{TalkID: "advent-01", Title: "Demystifying Elliptic Curves", Venue: "Main", Eligible: true}}}}
	response := httptest.NewRecorder()
	h.productionCut(response, httptest.NewRequest(http.MethodGet, "/production/cuts/edit?conference=atx22&talk_id=advent-01", nil))
	if response.Code != 200 {
		t.Fatalf("status %d: %s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	for _, want := range []string{"media-preview-subtitles", "Place ad break", `"isAd":true`, `"outMs":582450`, "media-preview-coarse-marks", "setTimelineMarkers", "data-transcript-search", "Previous transcript match", "Next transcript match"} {
		if !strings.Contains(body, want) {
			t.Fatalf("editor omitted %q", want)
		}
	}
	for _, removed := range []string{"transcript-list", "data-audio-editor"} {
		if strings.Contains(body, removed) {
			t.Fatalf("removed transcript interface remains: %s", removed)
		}
	}
	// Optional local visual-review artifact, rendered from the production templates.
	if directory := os.Getenv("STREAMCTL_AUDIO_REVIEW_DIR"); directory != "" {
		if err := os.MkdirAll(directory, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "index.html"), response.Body.Bytes(), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAnalysisRejectsCrossConferenceAndUnprotectedMutation(t *testing.T) {
	h := &Handler{}
	for _, request := range []*http.Request{
		httptest.NewRequest(http.MethodPost, "/production/media/analysis?conference=atx22&path=atx22/recordings/test.mp4", nil),
		httptest.NewRequest(http.MethodGet, "/production/media/analysis?conference=atx22&path=other/recordings/test.mp4", nil),
	} {
		response := httptest.NewRecorder()
		h.productionMediaAnalysis(response, request)
		if response.Code != 400 && response.Code != 405 {
			t.Fatalf("unexpected status: %d", response.Code)
		}
	}
}

func TestCutSaveAcceptsEmptyAdSlotsAndKeepsTheSplit(t *testing.T) {
	database := productionHandlerTestDB(t)
	h := &Handler{DB: database}
	values := url.Values{"conference": {"atx22"}, "talk_id": {"talk"},
		"source":      {"atx22/recordings/talk.mp4", "", "atx22/recordings/talk.mp4"},
		"source_type": {"video", "video", "video"}, "in_ms": {"100", "0", "500"}, "out_ms": {"500", "0", "1000"}, "is_ad": {"false", "true", "false"}}
	request := httptest.NewRequest(http.MethodPost, "/production/cuts/save", strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	h.productionCutsSave(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("save: %d %s", response.Code, response.Body.String())
	}
	got, err := database.ListProductionCuts("atx22")
	if err != nil {
		t.Fatal(err)
	}
	if len(got["talk"]) != 3 || !got["talk"][1].IsAd || got["talk"][0].OutMS != got["talk"][2].InMS {
		t.Fatalf("saved split changed: %+v", got)
	}
}

func TestCompleteAnalysisIsCachedUnlessForceRequested(t *testing.T) {
	database := productionHandlerTestDB(t)
	source := "atx22/recordings/talk.mp4"
	bin := t.TempDir()
	script := `#!/bin/sh
case "$*" in
 *.analysis.v1.json*) printf '%s' '{"version":1,"source":"atx22/recordings/talk.mp4","durationMs":1000,"transcriptStatus":"complete","segments":[]}' ;;
 *) printf '%s' '{"version":1,"source":{"path":"atx22/recordings/talk.mp4"},"proxy":{"path":"atx22/recordings/workspace/talk.proxy.mp4","durationMs":1000}}' ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "rclone"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	h := &Handler{DB: database, Remote: "test:bucket"}
	for _, force := range []bool{false, true} {
		values := url.Values{"conference": {"atx22"}, "path": {source}}
		if force {
			values.Set("force", "true")
		}
		request := httptest.NewRequest(http.MethodPost, "/production/media/analyze", strings.NewReader(values.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		h.productionMediaAnalysis(response, request)
		want := http.StatusOK
		if force {
			want = http.StatusAccepted
		}
		if response.Code != want {
			t.Fatalf("force %v: %d %s", force, response.Code, response.Body.String())
		}
	}
	job, err := database.ProductionProxyJobBySource(source)
	if err != nil || !job.AnalysisOnly || job.Status != "queued" {
		t.Fatalf("expected queued analysis-only refresh: %+v %v", job, err)
	}
}
