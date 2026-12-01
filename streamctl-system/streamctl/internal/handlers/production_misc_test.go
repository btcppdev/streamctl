package handlers

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"streamctl/internal/btcppclient"
)

func TestMiscWorkspaceWorksWithoutBTCPPAndDisablesConferenceControls(t *testing.T) {
	database := productionHandlerTestDB(t)

	// Intentionally leave BTCPP nil: misc must work without conference API access.
	h := &Handler{DB: database, funcs: template.FuncMap{}}

	// Overview renders misc with disabled Cuts & Published recordings cards and nav items.
	rec := httptest.NewRecorder()
	h.productionHome(rec, httptest.NewRequest(http.MethodGet, "/production?conference=misc", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("overview status = %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`value="misc" selected`,
		`<span aria-disabled="true" title="Cuts require a conference talk schedule">Cuts</span>`,
		`<span aria-disabled="true" title="Templates are disabled in the Misc workspace">Templates</span>`,
		`Disabled in Misc workspace`,
		`href="/production/renders?conference=misc"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("misc overview missing %q", want)
		}
	}
	if strings.Contains(body, "bitcoin++ production API is not configured") {
		t.Fatalf("misc overview should not show BTCPP error")
	}

	// Cuts and Templates pages render disabled states cleanly.
	rec = httptest.NewRecorder()
	h.productionTimestamp(rec, httptest.NewRequest(http.MethodGet, "/production/cuts?conference=misc", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Cuts disabled in Misc workspace") {
		t.Fatalf("misc cuts page = %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.productionTemplates(rec, httptest.NewRequest(http.MethodGet, "/production/templates?conference=misc", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Templates disabled in Misc workspace") {
		t.Fatalf("misc templates page = %d: %s", rec.Code, rec.Body.String())
	}

	// Direct mutations to cuts or templates in misc are rejected.
	cutReq := httptest.NewRequest(http.MethodPost, "/production/cuts/save", strings.NewReader(url.Values{"conference": {"misc"}, "talk_id": {"t1"}}.Encode()))
	cutReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.productionCutsSave(rec, cutReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("misc cut save = %d, want 400", rec.Code)
	}
	tmplReq := httptest.NewRequest(http.MethodPost, "/production/templates/create", strings.NewReader(url.Values{"conference": {"misc"}, "name": {"Intro"}}.Encode()))
	tmplReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.productionTemplateCreate(rec, tmplReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("misc template create = %d, want 400", rec.Code)
	}

	// Renders page disables batch creation and talk inclusion, and allows blank render creation.
	rec = httptest.NewRecorder()
	h.productionRenders(rec, httptest.NewRequest(http.MethodGet, "/production/renders?conference=misc", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("misc renders page = %d: %s", rec.Code, rec.Body.String())
	}
	rendersBody := rec.Body.String()
	for _, want := range []string{
		`id="batch-render-trigger" disabled`,
		`name="include_talks" value="true" disabled`,
	} {
		if !strings.Contains(rendersBody, want) {
			t.Fatalf("misc renders page missing %q", want)
		}
	}

	// Reject talk-based or website-registered render creation in misc.
	for _, form := range []url.Values{
		{"conference": {"misc"}, "name": {"Bad"}, "include_talks": {"true"}, "template_id": {"-1"}},
		{"conference": {"misc"}, "name": {"Bad"}, "register_recording": {"true"}, "recording_talk_id": {"t1"}},
	} {
		req := httptest.NewRequest(http.MethodPost, "/production/renders/create", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec = httptest.NewRecorder()
		h.productionRenderCreate(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("misc invalid render create (%v) = %d, want 400", form, rec.Code)
		}
	}

	// Blank render creation succeeds and editor includes audio analysis UI.
	createForm := url.Values{"conference": {"misc"}, "name": {"Promo clip"}}
	createReq := httptest.NewRequest(http.MethodPost, "/production/renders/create", strings.NewReader(createForm.Encode()))
	createReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.productionRenderCreate(rec, createReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("misc blank render create = %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	renders, err := database.ListProductionRenders("misc")
	if err != nil || len(renders) != 1 || renders[0].Name != "Promo clip" {
		t.Fatalf("misc renders = %+v, err=%v", renders, err)
	}

	editRec := httptest.NewRecorder()
	h.productionRenderEdit(editRec, httptest.NewRequest(http.MethodGet, "/production/renders/edit?conference=misc&id="+strconv.FormatInt(renders[0].ID, 10), nil))
	if editRec.Code != http.StatusOK {
		t.Fatalf("misc render edit = %d: %s", editRec.Code, editRec.Body.String())
	}
	editBody := editRec.Body.String()
	for _, want := range []string{
		`createProductionAudioAnalysis`,
		`audioAnalysis.load(segment.src,segment.type)`,
		`isMisc:isMiscWorkspace`,
	} {
		if !strings.Contains(editBody, want) {
			t.Fatalf("render editor missing %q", want)
		}
	}
}

func TestBroadcastCatalogExcludesMiscWorkspace(t *testing.T) {
	h := &Handler{BTCPP: productionCandidatesStub{
		conferences: []btcppclient.Conference{{Tag: "berlin26", Description: "Berlin 2026"}},
		candidates:  []btcppclient.Candidate{{TalkID: "talk-1", Title: "Talk 1"}},
	}}
	rec := httptest.NewRecorder()
	h.broadcastCatalog(rec, httptest.NewRequest(http.MethodGet, "/broadcast/catalog", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("broadcast catalog = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"misc"`) {
		t.Fatalf("broadcast catalog should not include misc workspace: %s", rec.Body.String())
	}
}
