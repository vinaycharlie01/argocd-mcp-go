package argocd

import (
	"strings"
	"testing"
	"unicode/utf8"

	client "github.com/vinaycharlie01/argocd-mcp-go/internal/clients/argocd"
	"github.com/vinaycharlie01/argocd-mcp-go/internal/toolkit"
)

const liveDeploy = `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web","namespace":"prod","uid":"u1","resourceVersion":"9",
"annotations":{"kubectl.kubernetes.io/last-applied-configuration":"{}"},"labels":{"app.kubernetes.io/name":"web"}},
"spec":{"replicas":5,"template":{"spec":{"containers":[{"name":"istio-proxy","image":"proxy:1"},{"name":"app","image":"web:1.0","imagePullPolicy":"IfNotPresent"}]}}},
"status":{"readyReplicas":5}}`

const targetDeploy = `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web","labels":{"app.kubernetes.io/name":"web","team":"pay"}},
"spec":{"replicas":3,"template":{"spec":{"containers":[{"name":"app","image":"web:1.1"}]}}}}`

func managedFixture() []client.ResourceDiff {
	return []client.ResourceDiff{
		{Group: "apps", Kind: "Deployment", Namespace: "prod", Name: "web", TargetState: targetDeploy, LiveState: liveDeploy},
		{Kind: "Service", Namespace: "prod", Name: "web", TargetState: `{"kind":"Service","spec":{"port":80}}`, LiveState: `{"kind":"Service","spec":{"port":80},"status":{}}`},
		{Kind: "ConfigMap", Namespace: "prod", Name: "new", TargetState: `{"kind":"ConfigMap"}`},
		{Kind: "ConfigMap", Namespace: "prod", Name: "old", LiveState: `{"kind":"ConfigMap"}`, TargetState: "null"},
	}
}

func changesByPath(r ResourceDiffSummary) map[string]Change {
	m := map[string]Change{}
	for _, c := range r.Changes {
		m[c.Path] = c
	}

	return m
}

func TestDiffSubsetMode(t *testing.T) {
	cs := session(t, &fakeAPI{managed: managedFixture()})
	var out diffOutput
	call(t, cs, "argocd_get_application_diff", map[string]any{"name": "app"}, &out)

	if out.Managed != 4 || out.Modified != 1 || out.Missing != 1 || out.Extra != 1 || out.InSync != 1 || out.Count != 3 {
		t.Fatalf("counts: %+v", out)
	}
	if out.Resources[0].Kind != "Deployment" || out.Resources[1].State != StateMissing || out.Resources[2].State != StateExtra {
		t.Fatalf("order: %+v", out.Resources)
	}
	got := changesByPath(out.Resources[0])
	if c := got["spec.replicas"]; c.Op != OpReplace || c.Live != 5.0 || c.Desired != 3.0 {
		t.Errorf("replicas: %+v", c)
	}
	if c := got["spec.template.spec.containers[name=app].image"]; c.Op != OpReplace || c.Live != "web:1.0" || c.Desired != "web:1.1" {
		t.Errorf("image: %+v", c)
	}
	if c := got["metadata.labels.team"]; c.Op != OpAdd || c.Desired != "pay" {
		t.Errorf("label: %+v", c)
	}
	// Subset mode: defaulted fields, injected sidecars, status and server metadata are not changes.
	if len(got) != 3 {
		t.Errorf("unexpected changes: %+v", out.Resources[0].Changes)
	}
}

func TestDiffPredictedModeAndFilters(t *testing.T) {
	m := []client.ResourceDiff{{
		Group: "apps", Kind: "Deployment", Namespace: "prod", Name: "web",
		TargetState: targetDeploy, LiveState: liveDeploy,
		NormalizedLiveState: `{"metadata":{"labels":{"app.kubernetes.io/name":"web","extra":"x"}},"spec":{"replicas":5}}`,
		PredictedLiveState:  `{"metadata":{"labels":{"app.kubernetes.io/name":"web"}},"spec":{"replicas":3}}`,
	}}
	m = append(m, managedFixture()[1:]...)
	cs := session(t, &fakeAPI{managed: m})
	var out diffOutput
	call(t, cs, "argocd_get_application_diff", map[string]any{"name": "app", "kind": "deployment"}, &out)
	if out.Managed != 1 || out.Count != 1 {
		t.Fatalf("filter: %+v", out)
	}
	got := changesByPath(out.Resources[0])
	if c := got[`metadata.labels.extra`]; c.Op != OpRemove || c.Live != "x" {
		t.Errorf("remove: %+v", out.Resources[0].Changes)
	}
	if len(got) != 2 {
		t.Errorf("changes: %+v", out.Resources[0].Changes)
	}

	call(t, cs, "argocd_get_application_diff", map[string]any{"name": "app", "includeInSync": true, "maxChanges": 1, "limit": 2}, &out)
	if out.Count != 2 || !out.Truncated || !out.Resources[0].ChangesTruncated || len(out.Resources[0].Changes) != 1 || out.Resources[0].ChangeCount != 2 {
		t.Fatalf("limits: %+v", out)
	}
}

func TestDiffValidationAndErrors(t *testing.T) {
	api := &fakeAPI{}
	cs := session(t, api)
	for _, args := range []map[string]any{
		{"name": "Bad_Name"},
		{"name": "ok", "namespace": "NS"},
		{"name": "ok", "limit": 1000},
		{"name": "ok", "maxChanges": -1},
	} {
		if code := errorCode(t, call(t, cs, "argocd_get_application_diff", args, nil)); code != toolkit.CodeInvalidInput {
			t.Errorf("%v: %s", args, code)
		}
	}
	if api.calls != 0 {
		t.Fatal("API called for invalid input")
	}
	cs = session(t, &fakeAPI{err: &client.APIError{Status: 403, Message: "x"}})
	if code := errorCode(t, call(t, cs, "argocd_get_application_diff", map[string]any{"name": "web"}, nil)); code != toolkit.CodeForbidden {
		t.Fatalf("code %s", code)
	}
}

func TestJoinKeyAndCompact(t *testing.T) {
	if p := joinKey(joinKey("metadata", "labels"), "app.kubernetes.io/name"); p != `metadata.labels["app.kubernetes.io/name"]` {
		t.Errorf("path %s", p)
	}
	long := make([]byte, 2000)
	for i := range long {
		long[i] = 'a'
	}
	if s, _ := compact(string(long)).(string); len(s) > maxDiffValueBytes+20 {
		t.Errorf("not truncated: %d", len(s))
	}
}

func TestCompactKeepsRunesWhole(t *testing.T) {
	s := strings.Repeat("é", maxDiffValueBytes) // 2 bytes per rune
	got, _ := compact(s).(string)
	if !utf8.ValidString(got) || !strings.HasSuffix(got, "…(truncated)") {
		t.Fatalf("bad truncation: %q", got[len(got)-20:])
	}
}
