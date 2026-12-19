package argocd

import (
	"strings"
	"testing"

	client "github.com/vinaycharlie01/argocd-mcp-go/internal/clients/argocd"
	"github.com/vinaycharlie01/argocd-mcp-go/internal/toolkit"
)

func TestSyncWindows(t *testing.T) {
	allow := client.SyncWindow{Kind: "allow", Schedule: "0 9 * * 1-5", Duration: "8h"}
	deny := client.SyncWindow{Kind: "deny", Schedule: "0 0 * * 6", Duration: "48h", ManualSync: true}
	cases := []struct {
		name         string
		resp         client.SyncWindowsResponse
		wantAuto     bool
		wantInSummry string
	}{
		{"none", client.SyncWindowsResponse{CanSync: true}, true, "any time"},
		{"allow open", client.SyncWindowsResponse{CanSync: true, ActiveWindows: []client.SyncWindow{allow}, AssignedWindows: []client.SyncWindow{allow}}, true, "both"},
		{"allow closed", client.SyncWindowsResponse{CanSync: false, AssignedWindows: []client.SyncWindow{allow}}, false, "blocked now"},
		{"deny manual ok", client.SyncWindowsResponse{CanSync: true, ActiveWindows: []client.SyncWindow{deny}, AssignedWindows: []client.SyncWindow{deny}}, false, "Manual sync is allowed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp := c.resp
			api := &fakeAPI{windows: &resp}
			var out syncWindowsOutput
			call(t, session(t, api), "argocd_get_sync_windows", map[string]any{"name": "web", "project": "p"}, &out)
			if out.CanSync != c.resp.CanSync || out.AutomatedSyncAllowed != c.wantAuto || !strings.Contains(out.Summary, c.wantInSummry) {
				t.Fatalf("%+v", out)
			}
			if out.ActiveWindows == nil || out.AssignedWindows == nil || api.lastRef.Project != "p" {
				t.Fatalf("%+v ref=%+v", out, api.lastRef)
			}
		})
	}
}

func historyApp() *client.Application {
	a := app("web", "default")
	a.Status.Sync.Revision = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	a.Status.History = []client.HistoryEntry{
		{ID: 1, Revision: "1111111aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		{ID: 2, Revision: "2222222aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
	}

	return &a
}

func TestRevisionMetadataDefaultsAndHistory(t *testing.T) {
	api := &fakeAPI{app: historyApp(), revMeta: &client.RevisionMetadata{
		Author: "Dev <dev@example.com>", Date: "2026-12-01T10:00:00Z", Message: "fix: retry", Tags: []string{"v1.2.0"}, SignatureInfo: "gpg: Good signature",
	}}
	cs := session(t, api)

	var out revisionOutput
	call(t, cs, "argocd_get_revision_metadata", map[string]any{"name": "web"}, &out)
	if out.Revision != api.app.Status.Sync.Revision || api.lastRev.Revision != out.Revision || out.Author == "" || !out.Signed || out.RepoURL == "" {
		t.Fatalf("default: %+v q=%+v", out, api.lastRev)
	}
	if api.lastRev.SourceIndex != nil || api.lastRev.VersionID != nil {
		t.Fatalf("single-source app must not send sourceIndex/versionId: %+v", api.lastRev)
	}

	call(t, cs, "argocd_get_revision_metadata", map[string]any{"name": "web", "historyId": 1}, &out)
	if out.Revision != "1111111aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || out.HistoryID != 1 {
		t.Fatalf("history: %+v", out)
	}

	call(t, cs, "argocd_get_revision_metadata", map[string]any{"name": "web", "revision": "abc1234"}, &out)
	if api.lastRev.Revision != "abc1234" {
		t.Fatalf("explicit: %+v", api.lastRev)
	}
}

func TestRevisionMetadataMultiSource(t *testing.T) {
	a := historyApp()
	a.Spec.Source = nil
	a.Spec.Sources = []client.Source{{RepoURL: "https://charts.example.com", Chart: "web"}, {RepoURL: "https://git.example.com/values"}}
	a.Status.Sync.Revisions = []string{"1.0.0", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
	a.Status.History = []client.HistoryEntry{{ID: 7, Revisions: []string{"0.9.0", "ccccccccccccccccccccccccccccccccccccccc0"}}}
	api := &fakeAPI{app: a, revMeta: &client.RevisionMetadata{Message: strings.Repeat("é", maxCommitMessageBytes)}}
	cs := session(t, api)

	var out revisionOutput
	call(t, cs, "argocd_get_revision_metadata", map[string]any{"name": "web", "sourceIndex": 1, "historyId": 7}, &out)
	if out.Revision != "ccccccccccccccccccccccccccccccccccccccc0" || out.RepoURL != "https://git.example.com/values" || out.SourceIndex == nil || *out.SourceIndex != 1 {
		t.Fatalf("%+v", out)
	}
	if api.lastRev.SourceIndex == nil || *api.lastRev.SourceIndex != 1 || api.lastRev.VersionID == nil || *api.lastRev.VersionID != 7 {
		t.Fatalf("query: %+v", api.lastRev)
	}
	if !out.MessageTruncated || len(out.Message) > maxCommitMessageBytes || !strings.HasSuffix(out.Message, "é") {
		t.Fatalf("truncation: len=%d truncated=%v", len(out.Message), out.MessageTruncated)
	}

	// Source 0 is a Helm chart: refused before calling the metadata API.
	before := api.calls
	if code := errorCode(t, call(t, cs, "argocd_get_revision_metadata", map[string]any{"name": "web"}, nil)); code != toolkit.CodeInvalidInput {
		t.Fatalf("helm source: %q", code)
	}
	if api.calls != before+1 { // only GetApplication
		t.Fatalf("calls %d -> %d", before, api.calls)
	}
}

func TestRevisionMetadataValidation(t *testing.T) {
	api := &fakeAPI{app: historyApp()}
	cs := session(t, api)
	for _, args := range []map[string]any{
		{"name": "web", "revision": "main"},
		{"name": "web", "revision": "abc"},
		{"name": "web", "revision": "abc1234", "historyId": 1},
		{"name": "web", "historyId": -1},
		{"name": "web", "sourceIndex": -1},
	} {
		if code := errorCode(t, call(t, cs, "argocd_get_revision_metadata", args, nil)); code != toolkit.CodeInvalidInput {
			t.Errorf("%v: %q", args, code)
		}
	}
	if api.calls != 0 {
		t.Fatalf("API called %d times", api.calls)
	}
	for _, args := range []map[string]any{
		{"name": "web", "historyId": 99},  // unknown history ID
		{"name": "web", "sourceIndex": 1}, // single-source app
	} {
		if code := errorCode(t, call(t, cs, "argocd_get_revision_metadata", args, nil)); code != toolkit.CodeInvalidInput {
			t.Errorf("%v: %q", args, code)
		}
	}
}
