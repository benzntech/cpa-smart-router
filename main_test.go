package main

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestIsPlaceholderProject(t *testing.T) {
	placeholders := []string{
		"aicode-consumers",
		"test-project",
		"project-id",
		"  aicode-consumers  ",
		"TEST-PROJECT",
		"",
	}
	for _, p := range placeholders {
		if !isPlaceholderProject(p) {
			t.Errorf("expected %q to be identified as placeholder project", p)
		}
	}

	validProjects := []string{
		"my-gcp-project-12345",
		"prod-antigravity-99",
		"cloudcode-custom",
	}
	for _, p := range validProjects {
		if isPlaceholderProject(p) {
			t.Errorf("expected %q to be recognized as valid project", p)
		}
	}
}

func TestSanitizeAntigravityRequest_HeadersAndBody(t *testing.T) {
	// Setup headers containing aicode-consumers and mismatched client headers
	headers := http.Header{}
	headers.Set("x-goog-user-project", "aicode-consumers")
	headers.Set("x-machine-id", "test-mac-id")
	headers.Set("x-client-name", "my-client")
	headers.Set("x-vscode-sessionid", "sess-123")
	headers.Set("Authorization", "Bearer ya29.test")

	// Setup body containing placeholder project and string ideType metadata
	body := []byte(`{
		"project": "aicode-consumers",
		"metadata": {
			"ideType": "ANTIGRAVITY"
		},
		"contents": [{"role": "user", "parts": [{"text": "hello"}]}]
	}`)

	cleared, updatedBody, changed := sanitizeAntigravityRequest(headers, body, "gemini-3.8-flash-tiered", map[string]any{
		"provider": "antigravity",
	})

	if !changed {
		t.Fatalf("expected sanitizeAntigravityRequest to report changed = true")
	}

	// Verify headers cleared
	clearedMap := map[string]bool{}
	for _, h := range cleared {
		clearedMap[h] = true
	}

	if !clearedMap["x-goog-user-project"] {
		t.Errorf("expected x-goog-user-project to be in cleared headers")
	}
	if !clearedMap["x-machine-id"] {
		t.Errorf("expected x-machine-id to be in cleared headers")
	}
	if !clearedMap["x-client-name"] {
		t.Errorf("expected x-client-name to be in cleared headers")
	}
	if !clearedMap["x-vscode-sessionid"] {
		t.Errorf("expected x-vscode-sessionid to be in cleared headers")
	}

	// Verify body sanitized: project removed, metadata converted to numeric enums
	var doc map[string]any
	if err := json.Unmarshal(updatedBody, &doc); err != nil {
		t.Fatalf("failed to unmarshal updated body: %v", err)
	}

	if project, ok := doc["project"].(string); !ok || project != "aicode-consumers" {
		t.Errorf("expected Cloud Code body project to be preserved, found: %v", doc["project"])
	}

	meta, ok := doc["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("expected metadata object in doc")
	}

	if ide, ok := meta["ideType"].(float64); !ok || int(ide) != AntigravityIdeTypeEnum {
		t.Errorf("expected numeric ideType %d, got %v", AntigravityIdeTypeEnum, meta["ideType"])
	}
	if plat, ok := meta["platform"].(float64); !ok || int(plat) != AntigravityPlatformDarwinArm64 {
		t.Errorf("expected numeric platform %d, got %v", AntigravityPlatformDarwinArm64, meta["platform"])
	}
	if plug, ok := meta["pluginType"].(float64); !ok || int(plug) != AntigravityPluginTypeGeminiEnum {
		t.Errorf("expected numeric pluginType %d, got %v", AntigravityPluginTypeGeminiEnum, meta["pluginType"])
	}
}

func TestPickAuth_StrictAntigravityProjectFiltering(t *testing.T) {
	activeCfg.StrictAntigravityProject = true
	activeCfg.CooldownSeconds = 60
	authStats = map[string]*healthCounter{}

	candidates := []pluginapi.SchedulerAuthCandidate{
		{
			ID:         "ag-broken",
			Provider:   "antigravity",
			Priority:   10,
			Attributes: map[string]string{"project_id": "aicode-consumers"},
		},
		{
			ID:       "ag-valid",
			Provider: "antigravity",
			Priority: 5,
			Attributes: map[string]string{
				"project_id": "real-gcp-project-456",
			},
		},
	}

	reqBytes, _ := json.Marshal(pluginapi.SchedulerPickRequest{
		Candidates: candidates,
	})

	respBytes, err := pickAuth(reqBytes)
	if err != nil {
		t.Fatalf("pickAuth failed: %v", err)
	}

	var env envelope
	if err := json.Unmarshal(respBytes, &env); err != nil {
		t.Fatalf("unmarshal envelope failed: %v", err)
	}

	var pickResp pluginapi.SchedulerPickResponse
	if err := json.Unmarshal(env.Result, &pickResp); err != nil {
		t.Fatalf("unmarshal pick response failed: %v", err)
	}

	if pickResp.AuthID != "ag-valid" {
		t.Errorf("expected pickAuth to select 'ag-valid', got %q", pickResp.AuthID)
	}

	// A default-project account is never cooled down just for lacking a provisioned
	// project: request-time discovery may still recover one for it.
	if st := authStats["ag-broken"]; st != nil && st.CooldownEnd.After(time.Now()) {
		t.Errorf("expected 'ag-broken' to stay out of cooldown")
	}
}

func TestPickAuth_AllAntigravityCandidatesMissingProject(t *testing.T) {
	activeCfg.StrictAntigravityProject = true
	activeCfg.CooldownSeconds = 60
	activeCfg.Strategy = "fill-first"
	authStats = map[string]*healthCounter{}

	candidates := []pluginapi.SchedulerAuthCandidate{
		{
			ID:         "ag-1",
			Provider:   "antigravity",
			Attributes: map[string]string{"project_id": "aicode-consumers"},
		},
		{
			ID:         "ag-2",
			Provider:   "antigravity",
			Attributes: map[string]string{"project_id": "test-project"},
		},
	}

	reqBytes, _ := json.Marshal(pluginapi.SchedulerPickRequest{
		Candidates: candidates,
	})

	respBytes, err := pickAuth(reqBytes)
	if err != nil {
		t.Fatalf("pickAuth failed: %v", err)
	}

	var env envelope
	if err := json.Unmarshal(respBytes, &env); err != nil {
		t.Fatalf("unmarshal envelope failed: %v", err)
	}

	var pickResp pluginapi.SchedulerPickResponse
	if err := json.Unmarshal(env.Result, &pickResp); err != nil {
		t.Fatalf("unmarshal pick response failed: %v", err)
	}

	// Pool parity (#2334): the scheduler keeps the pool intact so the core can run
	// request-time discovery; it never emits gcp_project_required itself.
	if pickResp.Reject {
		t.Errorf("scheduler must not reject a non-empty pool (got %q)", pickResp.RejectCode)
	}
	if pickResp.AuthID == "" {
		t.Errorf("expected a selectable Antigravity account, got an empty AuthID")
	}
	for _, id := range []string{"ag-1", "ag-2"} {
		if st := authStats[id]; st != nil && st.CooldownEnd.After(time.Now()) {
			t.Errorf("%s must not be cooled down by the scheduler", id)
		}
	}
}
