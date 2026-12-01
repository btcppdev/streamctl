package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

var errInvalidProductionAnalysis = errors.New("invalid media analysis")

func productionAnalysisObjectKey(proxy string) string {
	return strings.TrimSuffix(proxy, ".mp4") + ".analysis.v1.json"
}

// Read only generated analysis belonging to the selected, prepared source. A
// missing analysis is normal for previews created before audio analysis existed.
func (h *Handler) readProductionAnalysis(ctx context.Context, proxy, source string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "rclone", "cat", h.remotePath(productionAnalysisObjectKey(proxy)))
	cmd.Env = rcloneEnv(h.RcloneConfig)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(pipe, (32<<20)+1))
	if readErr != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, readErr
	}
	if len(data) > 32<<20 {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, fmt.Errorf("%w: analysis exceeds supported size", errInvalidProductionAnalysis)
	}
	if err = cmd.Wait(); err != nil {
		return nil, err
	}
	var header struct {
		Version    int    `json:"version"`
		Source     string `json:"source"`
		DurationMS int64  `json:"durationMs"`
	}
	if json.Unmarshal(data, &header) != nil || header.Version != 1 || header.Source != source || header.DurationMS <= 0 {
		return nil, fmt.Errorf("%w: analysis does not match this source", errInvalidProductionAnalysis)
	}
	return data, nil
}

func (h *Handler) productionMediaAnalysis(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/production/media/analysis" && r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	conference := strings.TrimSpace(r.FormValue("conference"))
	source, err := validateRenderObjectKey(r.FormValue("path"))
	if err != nil || !validProductionConference(conference) || !strings.HasPrefix(source, conference+"/recordings/") || isProductionWorkspacePath(source) || !isVideoFile(source) {
		http.Error(w, "choose a source recording in this conference", http.StatusBadRequest)
		return
	}
	if h.DB == nil || h.Remote == "" {
		http.Error(w, "analysis is not configured", http.StatusServiceUnavailable)
		return
	}
	kind := r.FormValue("sourceType")
	if kind == "" {
		kind = "video"
	}
	if kind != "video" && kind != "chunkedVideo" {
		http.Error(w, "invalid source type", http.StatusBadRequest)
		return
	}
	proxy := productionProxyObjectKey(conference, mediaFile{Path: source, SourceType: kind})
	metadata, err := h.readProductionProxyMetadata(r.Context(), proxy)
	if err != nil || metadata.Source.Path != source {
		http.Error(w, "prepare this recording before analyzing it", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodPost {
		if data, err := h.readProductionAnalysis(r.Context(), proxy, source); err == nil {
			var existing struct {
				TranscriptStatus string `json:"transcriptStatus"`
			}
			_ = json.Unmarshal(data, &existing)
			if r.FormValue("force") != "true" && (existing.TranscriptStatus == "complete" || existing.TranscriptStatus == "no-audio") {
				_, _ = w.Write(data)
				return
			}
		}
		job, queued, err := h.DB.EnqueueProductionAnalysisJob(source, proxy)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if !job.AnalysisOnly {
			http.Error(w, "preview preparation is still running; analyze it when preparation finishes", http.StatusConflict)
			return
		}
		if queued {
			go h.dispatchGPUQueueOnce(context.Background())
		}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "queued"})
		return
	}
	var analysis json.RawMessage
	if data, err := h.readProductionAnalysis(r.Context(), proxy, source); err == nil {
		analysis = data
	}
	status, stage, detail := "missing", "", ""
	if analysis != nil {
		status = "finished"
	}
	if job, err := h.DB.ProductionProxyJobBySource(source); err == nil && job.AnalysisOnly {
		status, stage, detail = job.Status, job.Stage, job.LastError
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "stage": stage, "error": detail, "analysis": analysis})
}
