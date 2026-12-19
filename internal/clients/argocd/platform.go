package argocd

import (
	"context"
	"net/url"
	"strconv"
)

// The types in this file decode only the fields the tools report. Credentials
// (cluster config, repository passwords and keys, project role JWTs) are never
// decoded, so they cannot end up in a tool result.

// ConnectionState is the last connection check of a cluster or repository.
type ConnectionState struct {
	Status      string `json:"status,omitempty"`
	Message     string `json:"message,omitempty"`
	AttemptedAt string `json:"attemptedAt,omitempty"`
}

// GroupKind is a Kubernetes API group and kind.
type GroupKind struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
}

// SyncWindow is a project sync window.
type SyncWindow struct {
	Kind         string   `json:"kind"`
	Schedule     string   `json:"schedule"`
	Duration     string   `json:"duration"`
	Applications []string `json:"applications,omitempty"`
	Namespaces   []string `json:"namespaces,omitempty"`
	Clusters     []string `json:"clusters,omitempty"`
	ManualSync   bool     `json:"manualSync,omitempty"`
	TimeZone     string   `json:"timeZone,omitempty"`
	AndOperator  bool     `json:"andOperator,omitempty"`
	Description  string   `json:"description,omitempty"`
}

// ProjectRole is a project role, without its JWT tokens.
type ProjectRole struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Policies    []string `json:"policies,omitempty"`
	Groups      []string `json:"groups,omitempty"`
}

// Project is an Argo CD AppProject.
type Project struct {
	Metadata objectMeta `json:"metadata"`
	Spec     struct {
		Description                string        `json:"description,omitempty"`
		SourceRepos                []string      `json:"sourceRepos,omitempty"`
		SourceNamespaces           []string      `json:"sourceNamespaces,omitempty"`
		Destinations               []Destination `json:"destinations,omitempty"`
		Roles                      []ProjectRole `json:"roles,omitempty"`
		SyncWindows                []SyncWindow  `json:"syncWindows,omitempty"`
		ClusterResourceWhitelist   []GroupKind   `json:"clusterResourceWhitelist,omitempty"`
		ClusterResourceBlacklist   []GroupKind   `json:"clusterResourceBlacklist,omitempty"`
		NamespaceResourceWhitelist []GroupKind   `json:"namespaceResourceWhitelist,omitempty"`
		NamespaceResourceBlacklist []GroupKind   `json:"namespaceResourceBlacklist,omitempty"`
	} `json:"spec"`
}

type projectList struct {
	Items []Project `json:"items"`
}

// Cluster is a cluster registered in Argo CD, without its config.
type Cluster struct {
	Server          string            `json:"server"`
	Name            string            `json:"name"`
	Project         string            `json:"project,omitempty"`
	Namespaces      []string          `json:"namespaces,omitempty"`
	Labels          map[string]string `json:"labels,omitempty"`
	ConnectionState ConnectionState   `json:"connectionState"` // deprecated by Argo CD; fallback
	ServerVersion   string            `json:"serverVersion,omitempty"`
	Info            struct {
		ConnectionState   ConnectionState `json:"connectionState"`
		ServerVersion     string          `json:"serverVersion,omitempty"`
		ApplicationsCount int64           `json:"applicationsCount,omitempty"`
		CacheInfo         struct {
			ResourcesCount    int64  `json:"resourcesCount,omitempty"`
			APIsCount         int64  `json:"apisCount,omitempty"`
			LastCacheSyncTime string `json:"lastCacheSyncTime,omitempty"`
		} `json:"cacheInfo"`
	} `json:"info"`
}

type clusterList struct {
	Items []Cluster `json:"items"`
}

// Repository is a repository registered in Argo CD, without credentials.
type Repository struct {
	Repo            string          `json:"repo"`
	Name            string          `json:"name,omitempty"`
	Type            string          `json:"type,omitempty"`
	Project         string          `json:"project,omitempty"`
	EnableOCI       bool            `json:"enableOCI,omitempty"`
	ConnectionState ConnectionState `json:"connectionState"`
}

type repositoryList struct {
	Items []Repository `json:"items"`
}

// SyncWindowsResponse says whether an application may sync now.
type SyncWindowsResponse struct {
	ActiveWindows   []SyncWindow `json:"activeWindows"`
	AssignedWindows []SyncWindow `json:"assignedWindows"`
	CanSync         bool         `json:"canSync"`
}

// RevisionMetadata is the commit metadata of a Git revision.
type RevisionMetadata struct {
	Author        string   `json:"author,omitempty"`
	Date          string   `json:"date,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	Message       string   `json:"message,omitempty"`
	SignatureInfo string   `json:"signatureInfo,omitempty"`
}

// RevisionQuery selects the source of a multi-source application.
// Nil fields are not sent.
type RevisionQuery struct {
	Revision    string
	SourceIndex *int
	VersionID   *int64 // history ID, used with SourceIndex
}

// ListProjects lists the projects visible to the token's user.
func (c *Client) ListProjects(ctx context.Context) ([]Project, error) {
	var list projectList
	if err := c.get(ctx, url.Values{}, &list, "projects"); err != nil {
		return nil, err
	}

	return list.Items, nil
}

// ListClusters lists the clusters visible to the token's user.
func (c *Client) ListClusters(ctx context.Context) ([]Cluster, error) {
	var list clusterList
	if err := c.get(ctx, url.Values{}, &list, "clusters"); err != nil {
		return nil, err
	}

	return list.Items, nil
}

// ListRepositories lists the repositories visible to the token's user.
// forceRefresh makes Argo CD re-check each connection instead of using its cache.
func (c *Client) ListRepositories(ctx context.Context, forceRefresh bool) ([]Repository, error) {
	q := url.Values{}
	if forceRefresh {
		q.Set("forceRefresh", "true")
	}
	var list repositoryList
	if err := c.get(ctx, q, &list, "repositories"); err != nil {
		return nil, err
	}

	return list.Items, nil
}

// GetSyncWindows returns the sync windows that apply to an application.
func (c *Client) GetSyncWindows(ctx context.Context, ref AppRef) (*SyncWindowsResponse, error) {
	var w SyncWindowsResponse
	if err := c.get(ctx, ref.query(), &w, "applications", ref.Name, "syncwindows"); err != nil {
		return nil, err
	}

	return &w, nil
}

// GetRevisionMetadata returns the commit metadata of a Git revision of an application.
func (c *Client) GetRevisionMetadata(ctx context.Context, ref AppRef, r RevisionQuery) (*RevisionMetadata, error) {
	q := ref.query()
	if r.SourceIndex != nil {
		q.Set("sourceIndex", strconv.Itoa(*r.SourceIndex))
	}
	if r.VersionID != nil {
		q.Set("versionId", strconv.FormatInt(*r.VersionID, 10))
	}
	var m RevisionMetadata
	if err := c.get(ctx, q, &m, "applications", ref.Name, "revisions", r.Revision, "metadata"); err != nil {
		return nil, err
	}

	return &m, nil
}
