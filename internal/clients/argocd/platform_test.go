package argocd

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestListClustersNeverDecodesCredentials(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/clusters" {
			t.Errorf("path %s", r.URL.Path)
		}
		jsonResp(w, `{"items":[{"server":"https://prod","name":"prod",
			"config":{"bearerToken":"s3cret-token","tlsClientConfig":{"keyData":"s3cret-key"}},
			"info":{"connectionState":{"status":"Failed","message":"timeout"},"serverVersion":"1.30","applicationsCount":3,
			"cacheInfo":{"resourcesCount":42}}}]}`)
	})
	items, err := c.ListClusters(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Info.ConnectionState.Status != "Failed" || items[0].Info.ApplicationsCount != 3 || items[0].Info.CacheInfo.ResourcesCount != 42 {
		t.Fatalf("%+v", items)
	}
	b, _ := json.Marshal(items)
	if strings.Contains(string(b), "s3cret") {
		t.Fatalf("credentials decoded: %s", b)
	}
}

func TestListRepositoriesRefreshAndNoCredentials(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/repositories" || r.URL.Query().Get("forceRefresh") != "true" {
			t.Errorf("%s?%s", r.URL.Path, r.URL.RawQuery)
		}
		jsonResp(w, `{"items":[{"repo":"https://git","type":"git","password":"s3cret","sshPrivateKey":"s3cret",
			"connectionState":{"status":"Successful"}}]}`)
	})
	items, err := c.ListRepositories(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(items)
	if len(items) != 1 || items[0].ConnectionState.Status != "Successful" || strings.Contains(string(b), "s3cret") {
		t.Fatalf("%s", b)
	}
}

func TestListProjectsDropsRoleTokens(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/projects" {
			t.Errorf("path %s", r.URL.Path)
		}
		jsonResp(w, `{"items":[{"metadata":{"name":"pay"},"spec":{"sourceRepos":["*"],
			"roles":[{"name":"ci","policies":["p, proj:pay:ci, applications, get, pay/*, allow"],"jwtTokens":[{"iat":1,"id":"s3cret-id"}]}],
			"syncWindows":[{"kind":"deny","schedule":"* * * * *","duration":"1h","manualSync":true}]}}]}`)
	})
	items, err := c.ListProjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(items)
	if len(items) != 1 || items[0].Spec.Roles[0].Name != "ci" || !items[0].Spec.SyncWindows[0].ManualSync || strings.Contains(string(b), "s3cret") {
		t.Fatalf("%s", b)
	}
}

func TestGetSyncWindows(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/applications/web/syncwindows" || r.URL.Query().Get("appNamespace") != "team" {
			t.Errorf("%s?%s", r.URL.Path, r.URL.RawQuery)
		}
		jsonResp(w, `{"activeWindows":[{"kind":"deny"}],"assignedWindows":[{"kind":"deny"}],"canSync":false}`)
	})
	got, err := c.GetSyncWindows(context.Background(), AppRef{Name: "web", AppNamespace: "team"})
	if err != nil {
		t.Fatal(err)
	}
	if got.CanSync || len(got.ActiveWindows) != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestGetRevisionMetadataQuery(t *testing.T) {
	idx, ver := 1, int64(7)
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/api/v1/applications/web/revisions/abc1234/metadata" || q.Get("sourceIndex") != "1" || q.Get("versionId") != "7" {
			t.Errorf("%s?%s", r.URL.Path, r.URL.RawQuery)
		}
		jsonResp(w, `{"author":"Dev","date":"2026-12-01T10:00:00Z","message":"fix","tags":["v1"]}`)
	})
	m, err := c.GetRevisionMetadata(context.Background(), AppRef{Name: "web"}, RevisionQuery{Revision: "abc1234", SourceIndex: &idx, VersionID: &ver})
	if err != nil {
		t.Fatal(err)
	}
	if m.Author != "Dev" || m.Tags[0] != "v1" {
		t.Fatalf("%+v", m)
	}
}
