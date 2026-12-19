package argocd

import (
	"encoding/json"
	"strings"
	"testing"

	client "github.com/vinaycharlie01/argocd-mcp-go/internal/clients/argocd"
	"github.com/vinaycharlie01/argocd-mcp-go/internal/toolkit"
)

func project(name, desc string) client.Project {
	var p client.Project
	p.Metadata.Name = name
	p.Spec.Description = desc

	return p
}

func TestListProjectsSearchSortAndShape(t *testing.T) {
	p := project("payments", "Payments team")
	p.Spec.SourceRepos = []string{"https://git.example.com/pay/*"}
	p.Spec.Destinations = []client.Destination{{Server: "https://kubernetes.default.svc", Namespace: "pay-*"}}
	p.Spec.ClusterResourceWhitelist = []client.GroupKind{{Group: "", Kind: "Namespace"}}
	p.Spec.Roles = []client.ProjectRole{{Name: "ci", Policies: []string{"p, proj:payments:ci, applications, sync, payments/*, allow"}}}
	p.Spec.SyncWindows = []client.SyncWindow{{Kind: "deny", Schedule: "0 22 * * *", Duration: "8h"}}
	api := &fakeAPI{projects: []client.Project{project("web", "Frontend"), p, project("default", "")}}
	cs := session(t, api)

	var out projectsOutput
	call(t, cs, "argocd_list_projects", map[string]any{"search": "PAY"}, &out)
	if out.Total != 1 || out.Count != 1 {
		t.Fatalf("%+v", out)
	}
	got := out.Projects[0]
	if got.Name != "payments" || got.ClusterResourceWhitelist[0] != "core/Namespace" || got.Roles[0].Name != "ci" || got.SyncWindows[0].Kind != "deny" {
		t.Fatalf("%+v", got)
	}

	call(t, cs, "argocd_list_projects", map[string]any{"limit": 2}, &out)
	if out.Total != 3 || out.Count != 2 || out.Projects[0].Name != "default" || out.Projects[1].Name != "payments" {
		t.Fatalf("sort/limit: %+v", out)
	}
}

func cluster(name, server, status string) client.Cluster {
	c := client.Cluster{Name: name, Server: server}
	c.Info.ConnectionState.Status = status

	return c
}

func TestListClustersStatusAndFallbacks(t *testing.T) {
	failed := cluster("prod", "https://prod.example.com", "Failed")
	failed.Info.ConnectionState.Message = "dial tcp: i/o timeout"
	failed.Info.ApplicationsCount = 12
	legacy := cluster("old", "https://old.example.com", "")
	legacy.ConnectionState.Status = "Successful" // pre-2.x field
	legacy.ServerVersion = "1.27"
	api := &fakeAPI{clusters: []client.Cluster{
		failed, legacy,
		cluster("in-cluster", "https://kubernetes.default.svc", "Successful"),
		cluster("new", "https://new.example.com", ""),
	}}
	cs := session(t, api)

	var out clustersOutput
	call(t, cs, "argocd_list_clusters", nil, &out)
	if out.Total != 4 || out.ByStatus["Successful"] != 2 || out.ByStatus["Failed"] != 1 || out.ByStatus["Unknown"] != 1 {
		t.Fatalf("%+v", out)
	}
	for _, c := range out.Clusters {
		if c.Name == "old" && (c.ConnectionStatus != "Successful" || c.ServerVersion != "1.27") {
			t.Fatalf("legacy fallback: %+v", c)
		}
	}

	call(t, cs, "argocd_list_clusters", map[string]any{"connectionStatus": "failed"}, &out)
	if out.Count != 1 || out.Clusters[0].Name != "prod" || out.Clusters[0].ConnectionMessage == "" || out.Clusters[0].ApplicationsCount != 12 {
		t.Fatalf("%+v", out)
	}
}

func TestListRepositoriesFilters(t *testing.T) {
	ok := client.ConnectionState{Status: "Successful"}
	api := &fakeAPI{repos: []client.Repository{
		{Repo: "https://git.example.com/app", ConnectionState: ok},
		{Repo: "https://charts.example.com", Type: "helm", Project: "web", ConnectionState: client.ConnectionState{Status: "Failed", Message: "401"}},
		{Repo: "registry.example.com/charts", Type: "helm", EnableOCI: true, ConnectionState: ok},
	}}
	cs := session(t, api)

	var out repositoriesOutput
	call(t, cs, "argocd_list_repositories", map[string]any{"refresh": true}, &out)
	if !api.refresh || out.Total != 3 || out.ByStatus["Failed"] != 1 {
		t.Fatalf("refresh=%v %+v", api.refresh, out)
	}
	if out.Repositories[0].Type != "helm" || out.Repositories[1].Type != "git" || out.Repositories[2].Type != "oci" {
		t.Fatalf("types: %+v", out.Repositories)
	}

	call(t, cs, "argocd_list_repositories", map[string]any{"type": "helm", "project": "web", "connectionStatus": "Failed"}, &out)
	if out.Count != 1 || out.Repositories[0].ConnectionMessage != "401" {
		t.Fatalf("%+v", out)
	}
}

func TestPlatformValidationAndErrors(t *testing.T) {
	api := &fakeAPI{}
	cs := session(t, api)
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"argocd_list_projects", map[string]any{"limit": 501}},
		{"argocd_list_projects", map[string]any{"search": "a\nb"}},
		{"argocd_list_clusters", map[string]any{"connectionStatus": "Broken"}},
		{"argocd_list_repositories", map[string]any{"type": "svn"}},
		{"argocd_list_repositories", map[string]any{"project": "BAD"}},
	} {
		if code := errorCode(t, call(t, cs, c.tool, c.args, nil)); code != toolkit.CodeInvalidInput {
			t.Errorf("%s %v: code %q", c.tool, c.args, code)
		}
	}
	if api.calls != 0 {
		t.Fatalf("API called %d times for invalid input", api.calls)
	}

	api.err = client.ErrForbidden
	if code := errorCode(t, call(t, cs, "argocd_list_clusters", nil, nil)); code != toolkit.CodeForbidden {
		t.Fatalf("code %q", code)
	}
}

func TestEmptyListsAreArrays(t *testing.T) {
	cs := session(t, &fakeAPI{})
	for _, tool := range []string{"argocd_list_projects", "argocd_list_clusters", "argocd_list_repositories"} {
		res := call(t, cs, tool, nil, nil)
		b, _ := json.Marshal(res.StructuredContent)
		if strings.Contains(string(b), "null") {
			t.Errorf("%s: %s", tool, b)
		}
	}
}
