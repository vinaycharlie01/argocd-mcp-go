package argocd

import (
	"context"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	client "github.com/vinaycharlie01/argocd-mcp-go/internal/clients/argocd"
	"github.com/vinaycharlie01/argocd-mcp-go/internal/toolkit"
)

// Tools that describe the Argo CD platform rather than one application:
// projects, clusters and repositories. None of them returns credentials.

func registerPlatform(s *mcp.Server, t *Tools) {
	mcp.AddTool(s, &mcp.Tool{
		Name:  "argocd_list_projects",
		Title: "List Argo CD projects",
		Description: "List Argo CD projects (AppProjects) visible to the configured user, with what each allows: source repos, destinations " +
			"(cluster + namespace), allowed/denied resource kinds, sync windows and roles (name, groups, policies; JWT tokens are never returned). " +
			"Use it to explain why an app cannot deploy somewhere or why a sync is blocked. Optional name search.",
		Annotations: readOnly,
	}, t.listProjects)

	mcp.AddTool(s, &mcp.Tool{
		Name:  "argocd_list_clusters",
		Title: "List Argo CD clusters",
		Description: "List the clusters registered in Argo CD with connection status (Successful/Failed and message), Kubernetes version, " +
			"application and cached resource counts. Cluster credentials are never returned. Optional search and connectionStatus filters.",
		Annotations: readOnly,
	}, t.listClusters)

	mcp.AddTool(s, &mcp.Tool{
		Name:  "argocd_list_repositories",
		Title: "List Argo CD repositories",
		Description: "List the Git, Helm and OCI repositories registered in Argo CD with connection status and message. " +
			"Credentials are never returned. Set refresh=true to make Argo CD re-check every connection instead of using its cache. " +
			"Optional search, type, project and connectionStatus filters.",
		Annotations: readOnly,
	}, t.listRepositories)
}

func matchSearch(search string, fields ...string) bool {
	if search == "" {
		return true
	}
	s := strings.ToLower(search)
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), s) {
			return true
		}
	}

	return false
}

func groupKinds(in []client.GroupKind) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, gk := range in {
		g := gk.Group
		if g == "" {
			g = "core"
		}
		out = append(out, g+"/"+gk.Kind)
	}

	return out
}

// ---- argocd_list_projects ----

type projectsInput struct {
	Search string `json:"search,omitempty" jsonschema:"Only projects whose name or description contains this text (case-insensitive)."`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum projects to return (default 100, max 500)."`
}

// ProjectSummary is what argocd_list_projects reports for a project.
type ProjectSummary struct {
	Name                       string               `json:"name"`
	Description                string               `json:"description,omitempty"`
	SourceRepos                []string             `json:"sourceRepos,omitempty"`
	SourceNamespaces           []string             `json:"sourceNamespaces,omitempty"`
	Destinations               []client.Destination `json:"destinations,omitempty"`
	ClusterResourceWhitelist   []string             `json:"clusterResourceWhitelist,omitempty"`
	ClusterResourceBlacklist   []string             `json:"clusterResourceBlacklist,omitempty"`
	NamespaceResourceWhitelist []string             `json:"namespaceResourceWhitelist,omitempty"`
	NamespaceResourceBlacklist []string             `json:"namespaceResourceBlacklist,omitempty"`
	SyncWindows                []client.SyncWindow  `json:"syncWindows,omitempty"`
	Roles                      []client.ProjectRole `json:"roles,omitempty"`
}

type projectsOutput struct {
	Total    int              `json:"total"`
	Count    int              `json:"count"`
	Projects []ProjectSummary `json:"projects"`
}

func (t *Tools) listProjects(ctx context.Context, _ *mcp.CallToolRequest, in projectsInput) (*mcp.CallToolResult, projectsOutput, error) {
	if err := toolkit.Text("search", in.Search, 253); err != nil {
		return nil, projectsOutput{}, err
	}
	limit, err := toolkit.Limit("limit", in.Limit, 100, 500)
	if err != nil {
		return nil, projectsOutput{}, err
	}
	items, err := t.api.ListProjects(ctx)
	if err != nil {
		return nil, projectsOutput{}, wrap(err)
	}
	var projects []ProjectSummary
	for _, p := range items {
		if !matchSearch(in.Search, p.Metadata.Name, p.Spec.Description) {
			continue
		}
		projects = append(projects, ProjectSummary{
			Name:                       p.Metadata.Name,
			Description:                p.Spec.Description,
			SourceRepos:                p.Spec.SourceRepos,
			SourceNamespaces:           p.Spec.SourceNamespaces,
			Destinations:               p.Spec.Destinations,
			ClusterResourceWhitelist:   groupKinds(p.Spec.ClusterResourceWhitelist),
			ClusterResourceBlacklist:   groupKinds(p.Spec.ClusterResourceBlacklist),
			NamespaceResourceWhitelist: groupKinds(p.Spec.NamespaceResourceWhitelist),
			NamespaceResourceBlacklist: groupKinds(p.Spec.NamespaceResourceBlacklist),
			SyncWindows:                p.Spec.SyncWindows,
			Roles:                      p.Spec.Roles,
		})
	}
	sort.Slice(projects, func(i, j int) bool { return projects[i].Name < projects[j].Name })
	out := projectsOutput{Total: len(projects), Projects: capped(projects, limit)}
	out.Count = len(out.Projects)

	return nil, out, nil
}

// ---- argocd_list_clusters ----

type clustersInput struct {
	Search           string `json:"search,omitempty" jsonschema:"Only clusters whose name or server URL contains this text (case-insensitive)."`
	ConnectionStatus string `json:"connectionStatus,omitempty" jsonschema:"Only clusters with this connection status: Successful, Failed or Unknown (case-insensitive)."`
	Limit            int    `json:"limit,omitempty" jsonschema:"Maximum clusters to return (default 100, max 500)."`
}

// ClusterSummary is what argocd_list_clusters reports for a cluster.
type ClusterSummary struct {
	Name              string            `json:"name"`
	Server            string            `json:"server"`
	Project           string            `json:"project,omitempty"`
	ConnectionStatus  string            `json:"connectionStatus"`
	ConnectionMessage string            `json:"connectionMessage,omitempty"`
	LastChecked       string            `json:"lastChecked,omitempty"`
	ServerVersion     string            `json:"serverVersion,omitempty"`
	ApplicationsCount int64             `json:"applicationsCount"`
	ResourcesCount    int64             `json:"resourcesCount,omitempty"`
	LastCacheSync     string            `json:"lastCacheSync,omitempty"`
	Namespaces        []string          `json:"namespaces,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
}

type clustersOutput struct {
	Total    int              `json:"total"`
	Count    int              `json:"count"`
	ByStatus map[string]int   `json:"byStatus"`
	Clusters []ClusterSummary `json:"clusters"`
}

func validStatusFilter(field, v string) error {
	switch strings.ToLower(v) {
	case "", "successful", "failed", "unknown":
		return nil
	}

	return toolkit.Invalid("%s must be Successful, Failed or Unknown", field)
}

func validRepoType(field, v string) error {
	switch strings.ToLower(v) {
	case "", "git", "helm", "oci":
		return nil
	}

	return toolkit.Invalid("%s must be git, helm or oci", field)
}

func orUnknown(s string) string {
	if s == "" {
		return "Unknown"
	}

	return s
}

func (t *Tools) listClusters(ctx context.Context, _ *mcp.CallToolRequest, in clustersInput) (*mcp.CallToolResult, clustersOutput, error) {
	if err := toolkit.FirstError(
		toolkit.Text("search", in.Search, 253),
		validStatusFilter("connectionStatus", in.ConnectionStatus),
	); err != nil {
		return nil, clustersOutput{}, err
	}
	limit, err := toolkit.Limit("limit", in.Limit, 100, 500)
	if err != nil {
		return nil, clustersOutput{}, err
	}
	items, err := t.api.ListClusters(ctx)
	if err != nil {
		return nil, clustersOutput{}, wrap(err)
	}
	out := clustersOutput{ByStatus: map[string]int{}}
	for _, c := range items {
		if !matchSearch(in.Search, c.Name, c.Server) {
			continue
		}
		cs := c.Info.ConnectionState
		if cs.Status == "" {
			cs = c.ConnectionState
		}
		version := c.Info.ServerVersion
		if version == "" {
			version = c.ServerVersion
		}
		status := orUnknown(cs.Status)
		if in.ConnectionStatus != "" && !strings.EqualFold(status, in.ConnectionStatus) {
			continue
		}
		out.ByStatus[status]++
		out.Clusters = append(out.Clusters, ClusterSummary{
			Name:              c.Name,
			Server:            c.Server,
			Project:           c.Project,
			ConnectionStatus:  status,
			ConnectionMessage: cs.Message,
			LastChecked:       cs.AttemptedAt,
			ServerVersion:     version,
			ApplicationsCount: c.Info.ApplicationsCount,
			ResourcesCount:    c.Info.CacheInfo.ResourcesCount,
			LastCacheSync:     c.Info.CacheInfo.LastCacheSyncTime,
			Namespaces:        c.Namespaces,
			Labels:            c.Labels,
		})
	}
	sort.Slice(out.Clusters, func(i, j int) bool { return out.Clusters[i].Name < out.Clusters[j].Name })
	out.Total = len(out.Clusters)
	out.Clusters = capped(out.Clusters, limit)
	out.Count = len(out.Clusters)

	return nil, out, nil
}

// ---- argocd_list_repositories ----

type repositoriesInput struct {
	Search           string `json:"search,omitempty" jsonschema:"Only repositories whose URL or name contains this text (case-insensitive)."`
	Type             string `json:"type,omitempty" jsonschema:"Only repositories of this type: git, helm or oci."`
	Project          string `json:"project,omitempty" jsonschema:"Only repositories scoped to this project."`
	ConnectionStatus string `json:"connectionStatus,omitempty" jsonschema:"Only repositories with this connection status: Successful, Failed or Unknown (case-insensitive)."`
	Refresh          bool   `json:"refresh,omitempty" jsonschema:"Re-check every connection now instead of using Argo CD's cached state (slower)."`
	Limit            int    `json:"limit,omitempty" jsonschema:"Maximum repositories to return (default 100, max 500)."`
}

// RepositorySummary is what argocd_list_repositories reports for a repository.
type RepositorySummary struct {
	Repo              string `json:"repo"`
	Name              string `json:"name,omitempty"`
	Type              string `json:"type"`
	Project           string `json:"project,omitempty"`
	ConnectionStatus  string `json:"connectionStatus"`
	ConnectionMessage string `json:"connectionMessage,omitempty"`
	LastChecked       string `json:"lastChecked,omitempty"`
}

type repositoriesOutput struct {
	Total        int                 `json:"total"`
	Count        int                 `json:"count"`
	ByStatus     map[string]int      `json:"byStatus"`
	Repositories []RepositorySummary `json:"repositories"`
}

func (t *Tools) listRepositories(ctx context.Context, _ *mcp.CallToolRequest, in repositoriesInput) (*mcp.CallToolResult, repositoriesOutput, error) {
	if err := toolkit.FirstError(
		toolkit.Text("search", in.Search, 512),
		validRepoType("type", in.Type),
		toolkit.OptionalK8sName("project", in.Project),
		validStatusFilter("connectionStatus", in.ConnectionStatus),
	); err != nil {
		return nil, repositoriesOutput{}, err
	}
	limit, err := toolkit.Limit("limit", in.Limit, 100, 500)
	if err != nil {
		return nil, repositoriesOutput{}, err
	}
	items, err := t.api.ListRepositories(ctx, in.Refresh)
	if err != nil {
		return nil, repositoriesOutput{}, wrap(err)
	}
	out := repositoriesOutput{ByStatus: map[string]int{}}
	for _, r := range items {
		typ := r.Type
		if typ == "" {
			typ = "git" // Argo CD's default
		}
		if r.EnableOCI && typ == "helm" {
			typ = "oci"
		}
		status := orUnknown(r.ConnectionState.Status)
		switch {
		case !matchSearch(in.Search, r.Repo, r.Name),
			in.Type != "" && !strings.EqualFold(typ, in.Type),
			in.Project != "" && r.Project != in.Project,
			in.ConnectionStatus != "" && !strings.EqualFold(status, in.ConnectionStatus):
			continue
		}
		out.ByStatus[status]++
		out.Repositories = append(out.Repositories, RepositorySummary{
			Repo:              r.Repo,
			Name:              r.Name,
			Type:              typ,
			Project:           r.Project,
			ConnectionStatus:  status,
			ConnectionMessage: r.ConnectionState.Message,
			LastChecked:       r.ConnectionState.AttemptedAt,
		})
	}
	sort.Slice(out.Repositories, func(i, j int) bool { return out.Repositories[i].Repo < out.Repositories[j].Repo })
	out.Total = len(out.Repositories)
	out.Repositories = capped(out.Repositories, limit)
	out.Count = len(out.Repositories)

	return nil, out, nil
}
