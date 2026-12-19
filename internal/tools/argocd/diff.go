package argocd

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	client "github.com/vinaycharlie01/argocd-mcp-go/internal/clients/argocd"
	"github.com/vinaycharlie01/argocd-mcp-go/internal/toolkit"
)

// ---- argocd_get_application_diff ----

// Resource states reported by argocd_get_application_diff.
const (
	StateMissing  = "missing"  // in Git, not in the cluster: a sync creates it
	StateExtra    = "extra"    // in the cluster, not in Git: a sync with prune deletes it
	StateModified = "modified" // in both, with differences
	StateInSync   = "in_sync"
)

// Change operations, read as "what a sync would do to the live object".
const (
	OpAdd     = "add"
	OpRemove  = "remove"
	OpReplace = "replace"
)

const maxDiffValueBytes = 512

func registerDiff(s *mcp.Server, t *Tools) {
	mcp.AddTool(s, &mcp.Tool{
		Name:  "argocd_get_application_diff",
		Title: "Get application diff (why OutOfSync)",
		Description: "Explain why an Argo CD application is OutOfSync: for each managed resource, compare the desired state (Git) with the live state " +
			"and return its state (missing, extra, modified, in_sync) and field-level changes (path, op add/remove/replace, live and desired values). " +
			"Argo CD's ignoreDifferences and normalization apply; status and server-managed metadata are ignored. Secret data is masked by Argo CD. " +
			"By default only resources that differ are returned. Optional kind, namespace and resourceName filters.",
		Annotations: readOnly,
	}, t.getDiff)
}

type diffInput struct {
	appInput
	Kind          string `json:"kind,omitempty" jsonschema:"Only resources of this kind, e.g. Deployment (case-insensitive)."`
	Namespace     string `json:"namespace,omitempty" jsonschema:"Only resources in this namespace."`
	ResourceName  string `json:"resourceName,omitempty" jsonschema:"Only the resource with this name."`
	IncludeInSync bool   `json:"includeInSync,omitempty" jsonschema:"Also list resources that have no differences."`
	Limit         int    `json:"limit,omitempty" jsonschema:"Maximum resources to return (default 50, max 200)."`
	MaxChanges    int    `json:"maxChanges,omitempty" jsonschema:"Maximum changes listed per resource (default 50, max 500)."`
}

// Change is one field that differs between live and desired.
type Change struct {
	Path    string `json:"path"`
	Op      string `json:"op"`
	Live    any    `json:"live,omitempty"`
	Desired any    `json:"desired,omitempty"`
}

// ResourceDiffSummary is the diff of one managed resource.
type ResourceDiffSummary struct {
	Group            string   `json:"group,omitempty"`
	Kind             string   `json:"kind"`
	Namespace        string   `json:"namespace,omitempty"`
	Name             string   `json:"name"`
	State            string   `json:"state"`
	Hook             bool     `json:"hook,omitempty"`
	ChangeCount      int      `json:"changeCount"`
	ChangesTruncated bool     `json:"changesTruncated,omitempty"`
	Changes          []Change `json:"changes,omitempty"`
}

type diffOutput struct {
	Application string                `json:"application"`
	Managed     int                   `json:"managedResources"`
	Missing     int                   `json:"missing"`
	Extra       int                   `json:"extra"`
	Modified    int                   `json:"modified"`
	InSync      int                   `json:"inSync"`
	Count       int                   `json:"count"`
	Truncated   bool                  `json:"truncated"`
	Resources   []ResourceDiffSummary `json:"resources"`
}

func (t *Tools) getDiff(ctx context.Context, _ *mcp.CallToolRequest, in diffInput) (*mcp.CallToolResult, diffOutput, error) {
	ref, err := in.ref()
	if err != nil {
		return nil, diffOutput{}, err
	}
	if err := toolkit.FirstError(
		toolkit.Text("kind", in.Kind, 253),
		toolkit.OptionalNamespace("namespace", in.Namespace),
		toolkit.Text("resourceName", in.ResourceName, 253),
	); err != nil {
		return nil, diffOutput{}, err
	}
	limit, err := toolkit.Limit("limit", in.Limit, 50, 200)
	if err != nil {
		return nil, diffOutput{}, err
	}
	maxChanges, err := toolkit.Limit("maxChanges", in.MaxChanges, 50, 500)
	if err != nil {
		return nil, diffOutput{}, err
	}

	items, err := t.api.GetManagedResources(ctx, ref)
	if err != nil {
		return nil, diffOutput{}, wrap(err)
	}

	out := diffOutput{Application: ref.Name}
	var all []ResourceDiffSummary
	for i := range items {
		rd := &items[i]
		if in.Kind != "" && !strings.EqualFold(rd.Kind, in.Kind) {
			continue
		}
		if in.Namespace != "" && rd.Namespace != in.Namespace {
			continue
		}
		if in.ResourceName != "" && rd.Name != in.ResourceName {
			continue
		}
		out.Managed++
		sum := diffResource(rd)
		switch sum.State {
		case StateMissing:
			out.Missing++
		case StateExtra:
			out.Extra++
		case StateModified:
			out.Modified++
		default:
			out.InSync++
		}
		if sum.State == StateInSync && !in.IncludeInSync {
			continue
		}
		if len(sum.Changes) > maxChanges {
			sum.Changes, sum.ChangesTruncated = sum.Changes[:maxChanges], true
		}
		all = append(all, sum)
	}

	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if stateRank(a.State) != stateRank(b.State) {
			return stateRank(a.State) < stateRank(b.State)
		}

		return resourceKey(a.Group, a.Kind, a.Namespace, a.Name) < resourceKey(b.Group, b.Kind, b.Namespace, b.Name)
	})
	out.Resources, out.Truncated = capped(all, limit), len(all) > limit
	out.Count = len(out.Resources)

	return nil, out, nil
}

func stateRank(s string) int {
	switch s {
	case StateModified:
		return 0
	case StateMissing:
		return 1
	case StateExtra:
		return 2
	}

	return 3
}

// diffResource compares the desired and live state of one resource. It uses
// Argo CD's predicted and normalized live states when present (ignoreDifferences
// and defaulting already applied); otherwise it compares the raw target with
// the live object, considering only fields Git sets.
func diffResource(rd *client.ResourceDiff) ResourceDiffSummary {
	sum := ResourceDiffSummary{Group: rd.Group, Kind: rd.Kind, Namespace: rd.Namespace, Name: rd.Name, Hook: rd.Hook}

	target := decodeState(rd.TargetState)
	live := decodeState(rd.LiveState)
	switch {
	case target == nil && live == nil:
		sum.State = StateInSync

		return sum
	case live == nil:
		sum.State = StateMissing

		return sum
	case target == nil:
		sum.State = StateExtra

		return sum
	}

	desired, subset := decodeState(rd.PredictedLiveState), false
	if desired == nil {
		desired, subset = target, true
	}
	if n := decodeState(rd.NormalizedLiveState); n != nil {
		live = n
	}
	stripNoise(desired)
	stripNoise(live)

	var changes []Change
	diffValues("", live, desired, subset, &changes)
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	sum.Changes, sum.ChangeCount = changes, len(changes)
	if len(changes) > 0 || rd.Modified {
		sum.State = StateModified
	} else {
		sum.State = StateInSync
	}

	return sum
}

func decodeState(s string) map[string]any {
	if s == "" || s == "null" {
		return nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(s), &m) != nil || len(m) == 0 {
		return nil
	}

	return m
}

// stripNoise removes fields set by the API server or controllers that are
// never part of what Git declares.
func stripNoise(obj map[string]any) {
	delete(obj, "status")
	md, ok := obj["metadata"].(map[string]any)
	if !ok {
		return
	}
	for _, k := range []string{"managedFields", "resourceVersion", "uid", "generation", "creationTimestamp", "selfLink"} {
		delete(md, k)
	}
	if ann, ok := md["annotations"].(map[string]any); ok {
		delete(ann, "kubectl.kubernetes.io/last-applied-configuration")
		if len(ann) == 0 {
			delete(md, "annotations")
		}
	}
}

// diffValues appends the changes that turn live into desired. In subset mode
// fields absent from desired are ignored (Git does not set them, the API
// server defaulted them).
func diffValues(path string, live, desired any, subset bool, out *[]Change) {
	switch d := desired.(type) {
	case map[string]any:
		l, ok := live.(map[string]any)
		if !ok {
			break
		}
		for k, dv := range d {
			lv, inLive := l[k]
			p := joinKey(path, k)
			if !inLive {
				*out = append(*out, Change{Path: p, Op: OpAdd, Desired: compact(dv)})

				continue
			}
			diffValues(p, lv, dv, subset, out)
		}
		if !subset {
			for k, lv := range l {
				if _, ok := d[k]; !ok {
					*out = append(*out, Change{Path: joinKey(path, k), Op: OpRemove, Live: compact(lv)})
				}
			}
		}

		return
	case []any:
		l, ok := live.([]any)
		if !ok {
			break
		}
		if diffNamedLists(path, l, d, subset, out) {
			return
		}
		for i := range max(len(d), len(l)) {
			p := path + "[" + strconv.Itoa(i) + "]"
			switch {
			case i >= len(l):
				*out = append(*out, Change{Path: p, Op: OpAdd, Desired: compact(d[i])})
			case i >= len(d):
				if subset {
					continue
				}
				*out = append(*out, Change{Path: p, Op: OpRemove, Live: compact(l[i])})
			default:
				diffValues(p, l[i], d[i], subset, out)
			}
		}

		return
	}
	if !reflect.DeepEqual(live, desired) {
		*out = append(*out, Change{Path: orRoot(path), Op: OpReplace, Live: compact(live), Desired: compact(desired)})
	}
}

// diffNamedLists matches list items by their "name" field when every item on
// both sides has a unique one (containers, ports, env, volumes, ...), so a
// reordering or insertion is not reported as a change to every later index.
func diffNamedLists(path string, live, desired []any, subset bool, out *[]Change) bool {
	lm, lorder, ok := byName(live)
	if !ok {
		return false
	}
	dm, dorder, ok := byName(desired)
	if !ok {
		return false
	}
	for _, n := range dorder {
		p := path + "[name=" + n + "]"
		if lv, ok := lm[n]; ok {
			diffValues(p, lv, dm[n], subset, out)
		} else {
			*out = append(*out, Change{Path: p, Op: OpAdd, Desired: compact(dm[n])})
		}
	}
	for _, n := range lorder {
		if _, ok := dm[n]; !ok && !subset {
			*out = append(*out, Change{Path: path + "[name=" + n + "]", Op: OpRemove, Live: compact(lm[n])})
		}
	}

	return true
}

func byName(items []any) (map[string]any, []string, bool) {
	if len(items) == 0 {
		return nil, nil, false
	}
	m := make(map[string]any, len(items))
	order := make([]string, 0, len(items))
	for _, it := range items {
		obj, ok := it.(map[string]any)
		if !ok {
			return nil, nil, false
		}
		n, ok := obj["name"].(string)
		if !ok || n == "" {
			return nil, nil, false
		}
		if _, dup := m[n]; dup {
			return nil, nil, false
		}
		m[n] = obj
		order = append(order, n)
	}

	return m, order, true
}

var plainKey = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$-]*$`)

// joinKey builds a readable path: spec.template.metadata.labels["app.kubernetes.io/name"].
func joinKey(path, k string) string {
	if !plainKey.MatchString(k) {
		return path + "[" + strconv.Quote(k) + "]"
	}
	if path == "" {
		return k
	}

	return path + "." + k
}

func orRoot(p string) string {
	if p == "" {
		return "."
	}

	return p
}

// compact bounds the size of a value placed in a change.
func compact(v any) any {
	switch x := v.(type) {
	case nil, bool, float64:
		return v
	case string:
		return truncateValue(x)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	if len(b) > maxDiffValueBytes {
		return truncateValue(string(b))
	}

	return v
}

// truncateValue cuts s to maxDiffValueBytes on a rune boundary and marks the cut.
func truncateValue(s string) string {
	if len(s) <= maxDiffValueBytes {
		return s
	}

	return truncateUTF8(s, maxDiffValueBytes) + "…(truncated)"
}
