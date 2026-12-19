package argocd

import (
	"context"
	"regexp"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	client "github.com/vinaycharlie01/argocd-mcp-go/internal/clients/argocd"
	"github.com/vinaycharlie01/argocd-mcp-go/internal/toolkit"
)

func registerSyncInfo(s *mcp.Server, t *Tools) {
	mcp.AddTool(s, &mcp.Tool{
		Name:  "argocd_get_sync_windows",
		Title: "Get sync windows (can it sync now?)",
		Description: "Say whether an Argo CD application may sync right now under its project's sync windows: canSync (manual sync), " +
			"automatedSyncAllowed, the windows active now and all windows assigned to the app (kind allow/deny, cron schedule, duration, time zone). " +
			"Use it when a sync or auto-sync does not happen.",
		Annotations: readOnly,
	}, t.getSyncWindows)

	mcp.AddTool(s, &mcp.Tool{
		Name:  "argocd_get_revision_metadata",
		Title: "Get commit details of a revision",
		Description: "Get the Git commit behind a deployment: author, date, message, tags and GPG signature info. " +
			"Defaults to the revision the application is synced to; or pass historyId (from argocd_get_application_history) " +
			"or a commit SHA as revision. For multi-source apps pass sourceIndex. Git sources only (not Helm charts).",
		Annotations: readOnly,
	}, t.getRevisionMetadata)
}

// ---- argocd_get_sync_windows ----

type syncWindowsOutput struct {
	Application          string              `json:"application"`
	CanSync              bool                `json:"canSync"`
	AutomatedSyncAllowed bool                `json:"automatedSyncAllowed"`
	Summary              string              `json:"summary"`
	ActiveWindows        []client.SyncWindow `json:"activeWindows"`
	AssignedWindows      []client.SyncWindow `json:"assignedWindows"`
}

// automatedSyncAllowed mirrors Argo CD's rule for automated syncs: any active
// deny window blocks; if allow windows are assigned, one must be active.
func automatedSyncAllowed(active, assigned []client.SyncWindow) bool {
	activeAllow := false
	for _, w := range active {
		switch w.Kind {
		case "deny":
			return false
		case "allow":
			activeAllow = true
		}
	}
	for _, w := range assigned {
		if w.Kind == "allow" && !activeAllow {
			return false
		}
	}

	return true
}

func syncWindowsSummary(canSync, auto bool, assigned int) string {
	switch {
	case assigned == 0:
		return "No sync windows apply to this application: it can sync at any time."
	case canSync && auto:
		return "Sync windows allow both manual and automated syncs right now."
	case canSync:
		return "Manual sync is allowed now, but automated sync is blocked by the current sync windows."
	default:
		return "Sync is blocked now by sync windows: neither manual nor automated sync will run until an allow window opens or the deny window ends."
	}
}

func (t *Tools) getSyncWindows(ctx context.Context, _ *mcp.CallToolRequest, in appInput) (*mcp.CallToolResult, syncWindowsOutput, error) {
	ref, err := in.ref()
	if err != nil {
		return nil, syncWindowsOutput{}, err
	}
	w, err := t.api.GetSyncWindows(ctx, ref)
	if err != nil {
		return nil, syncWindowsOutput{}, wrap(err)
	}
	out := syncWindowsOutput{
		Application:     ref.Name,
		CanSync:         w.CanSync,
		ActiveWindows:   w.ActiveWindows,
		AssignedWindows: w.AssignedWindows,
	}
	if out.ActiveWindows == nil {
		out.ActiveWindows = []client.SyncWindow{}
	}
	if out.AssignedWindows == nil {
		out.AssignedWindows = []client.SyncWindow{}
	}
	out.AutomatedSyncAllowed = automatedSyncAllowed(out.ActiveWindows, out.AssignedWindows)
	out.Summary = syncWindowsSummary(out.CanSync, out.AutomatedSyncAllowed, len(out.AssignedWindows))

	return nil, out, nil
}

// ---- argocd_get_revision_metadata ----

// Argo CD resolves revision metadata only for a commit SHA (SHA-1 or SHA-256, possibly abbreviated).
var commitSHA = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

const maxCommitMessageBytes = 8 << 10

type revisionInput struct {
	appInput
	Revision    string `json:"revision,omitempty" jsonschema:"Git commit SHA. Defaults to the revision the application is synced to."`
	HistoryID   int64  `json:"historyId,omitempty" jsonschema:"Deployment history ID (from argocd_get_application_history) whose revision to describe. Not with revision."`
	SourceIndex *int   `json:"sourceIndex,omitempty" jsonschema:"For multi-source applications: index of the source (0-based, default 0)."`
}

type revisionOutput struct {
	Application      string   `json:"application"`
	Revision         string   `json:"revision"`
	RepoURL          string   `json:"repoURL,omitempty"`
	SourceIndex      *int     `json:"sourceIndex,omitempty"`
	HistoryID        int64    `json:"historyId,omitempty"`
	Author           string   `json:"author,omitempty"`
	Date             string   `json:"date,omitempty"`
	Message          string   `json:"message,omitempty"`
	MessageTruncated bool     `json:"messageTruncated,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	Signed           bool     `json:"signed"`
	SignatureInfo    string   `json:"signatureInfo,omitempty"`
}

func (in revisionInput) validate() error {
	if in.Revision != "" && !commitSHA.MatchString(in.Revision) {
		return toolkit.Invalid("revision must be a Git commit SHA (7-64 hex characters); use argocd_get_application_history to find one")
	}
	if in.Revision != "" && in.HistoryID != 0 {
		return toolkit.Invalid("pass either revision or historyId, not both")
	}
	if in.HistoryID < 0 {
		return toolkit.Invalid("historyId must be positive")
	}
	if in.SourceIndex != nil && (*in.SourceIndex < 0 || *in.SourceIndex > 100) {
		return toolkit.Invalid("sourceIndex must be between 0 and 100")
	}

	return nil
}

// pick returns the single-source revision or the idx-th of a multi-source one.
func pick(single string, multi []string, isMulti bool, idx int) string {
	if !isMulti {
		return single
	}
	if idx < len(multi) {
		return multi[idx]
	}

	return ""
}

// truncateUTF8 cuts s to at most n bytes without splitting a rune.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}

	return s[:n]
}

func (t *Tools) getRevisionMetadata(ctx context.Context, _ *mcp.CallToolRequest, in revisionInput) (*mcp.CallToolResult, revisionOutput, error) {
	ref, err := in.ref()
	if err != nil {
		return nil, revisionOutput{}, err
	}
	if err := in.validate(); err != nil {
		return nil, revisionOutput{}, err
	}
	a, err := t.api.GetApplication(ctx, ref)
	if err != nil {
		return nil, revisionOutput{}, wrap(err)
	}

	isMulti := len(a.Spec.Sources) > 0
	idx := 0
	if in.SourceIndex != nil {
		idx = *in.SourceIndex
	}
	var src *client.Source
	switch {
	case isMulti && idx < len(a.Spec.Sources):
		src = &a.Spec.Sources[idx]
	case isMulti:
		return nil, revisionOutput{}, toolkit.Invalid("sourceIndex %d is out of range: the application has %d sources", idx, len(a.Spec.Sources))
	case idx != 0:
		return nil, revisionOutput{}, toolkit.Invalid("sourceIndex applies only to multi-source applications")
	default:
		src = a.Spec.Source
	}
	if src != nil && src.Chart != "" {
		return nil, revisionOutput{}, toolkit.Invalid("source %d is the Helm chart %q: commit metadata is only available for Git sources", idx, src.Chart)
	}

	rev := in.Revision
	switch {
	case in.HistoryID != 0:
		var entry *client.HistoryEntry
		for i := range a.Status.History {
			if a.Status.History[i].ID == in.HistoryID {
				entry = &a.Status.History[i]

				break
			}
		}
		if entry == nil {
			return nil, revisionOutput{}, toolkit.Invalid("history ID %d not found; use argocd_get_application_history to list IDs", in.HistoryID)
		}
		rev = pick(entry.Revision, entry.Revisions, isMulti, idx)
	case rev == "":
		rev = pick(a.Status.Sync.Revision, a.Status.Sync.Revisions, isMulti, idx)
	}
	if rev == "" {
		return nil, revisionOutput{}, toolkit.Invalid("no revision recorded for this application yet; pass revision explicitly")
	}

	q := client.RevisionQuery{Revision: rev}
	if isMulti {
		q.SourceIndex = &idx
		if in.HistoryID != 0 {
			q.VersionID = &in.HistoryID
		}
	}
	m, err := t.api.GetRevisionMetadata(ctx, ref, q)
	if err != nil {
		return nil, revisionOutput{}, wrap(err)
	}

	out := revisionOutput{
		Application:   ref.Name,
		Revision:      rev,
		HistoryID:     in.HistoryID,
		Author:        m.Author,
		Date:          m.Date,
		Message:       m.Message,
		Tags:          m.Tags,
		Signed:        m.SignatureInfo != "",
		SignatureInfo: m.SignatureInfo,
	}
	if src != nil {
		out.RepoURL = src.RepoURL
	}
	if isMulti {
		out.SourceIndex = &idx
	}
	if len(out.Message) > maxCommitMessageBytes {
		out.Message, out.MessageTruncated = truncateUTF8(out.Message, maxCommitMessageBytes), true
	}

	return nil, out, nil
}
