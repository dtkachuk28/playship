package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

// The catalog is an app's subscriptions and one-time products kept as
// files, one per item:
//
//	<dir>/subscriptions/<productId>.json   a Subscription, with its base plans
//	<dir>/products/<productId>.json        a OneTimeProduct, with its purchase options
//
// Unlike listings, these are not staged in an edit: each change takes
// effect at once.

// catalogKind is one of the two kinds of item in the catalog.
type catalogKind struct {
	dir   string // folder in the catalog, and the API collection's name
	items string // field holding the items in a list response
	what  string // the item, in words
	list  string // collection to list, and to send ":batchUpdate" to
	field string // field holding the item in one request of a batch
}

var catalogKinds = []catalogKind{
	{dir: "subscriptions", items: "subscriptions", what: "subscription", list: "subscriptions", field: "subscription"},
	{dir: "products", items: "oneTimeProducts", what: "one-time product", list: "oneTimeProducts", field: "oneTimeProduct"},
}

// catalogBatchSize is the most requests Google Play takes in one
// batchUpdate call, for either kind.
const catalogBatchSize = 100

// catalogBatches groups the pending changes into batchUpdate calls: one
// kind per call, in the order of changes, at most catalogBatchSize items
// each.
func catalogBatches(changes []catalogChange) [][]catalogChange {
	var batches [][]catalogChange
	for _, ch := range changes {
		if ch.Action == "unchanged" {
			continue
		}
		last := len(batches) - 1
		if last < 0 || batches[last][0].kind.dir != ch.kind.dir || len(batches[last]) == catalogBatchSize {
			batches = append(batches, nil)
			last++
		}
		batches[last] = append(batches[last], ch)
	}
	return batches
}

// sendCatalogBatch creates and updates the items of one batch. An update
// names the fields that changed. A new item is sent with allowMissing,
// which makes Google Play create it and ignore the mask.
func sendCatalogBatch(ctx context.Context, c *play.Client, pkg, regionsVersion string, batch []catalogChange) error {
	kind := batch[0].kind
	requests := make([]play.Object, 0, len(batch))
	for _, ch := range batch {
		req := play.Object{
			kind.field:       ch.obj,
			"regionsVersion": play.Object{"version": regionsVersion},
			"updateMask":     strings.Join(ch.Fields, ","),
		}
		if ch.Action == "create" {
			req["allowMissing"] = true
			req["updateMask"] = play.UpdateMask(ch.obj)
		}
		requests = append(requests, req)
	}
	_, err := c.Do(ctx, http.MethodPost, play.AppPath(pkg, kind.list)+":batchUpdate", nil, play.Object{"requests": requests})
	return err
}

var catalogID = regexp.MustCompile(`^[a-z0-9][a-z0-9._]*$`)

// Both resources use the ID as a file name. Only the subscription
// schema specifies a 40-character limit.
func validCatalogID(dir, id string) bool {
	return catalogID.MatchString(id) && (dir != "subscriptions" || len(id) <= 40)
}

func newCatalogCmd(a *app) *cobra.Command {
	cmd := group("catalog", "Keep subscriptions and one-time products in files",
		`Pull an app's subscriptions and one-time products into a folder of JSON
files, change them, and push the changes back: one file per item, so the
catalog can live in version control and changes can be reviewed.

  <dir>/subscriptions/<productId>.json   a subscription, with its base plans
  <dir>/products/<productId>.json        a one-time product, with its purchase options

Subscription offers and one-time product offers are not part of the
catalog; manage them with "playship subscriptions offers" and "playship
products offers".

Both commands check all pages for valid, unique product IDs and the
selected package before changing files or products.`)
	cmd.AddCommand(newCatalogPullCmd(a), newCatalogPushCmd(a))
	return cmd
}

func newCatalogPullCmd(a *app) *cobra.Command {
	var dir string
	cmd := &cobra.Command{
		Use:   "pull",
		Short: "Write every subscription and one-time product to files",
		Long: `Write every subscription and one-time product of the app to the folder,
one JSON file per item, replacing files of the same name. Files of items
that are no longer on Google Play are left alone, and listed.`,
		Example: "  playship catalog pull --dir catalog",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(dir) == "" {
				return usagef("--dir is required")
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			remote, err := catalogRemote(cmd.Context(), c, pkg)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return usagef("cannot create --dir: %v", err)
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				return usagef("cannot open --dir: %v", err)
			}
			defer root.Close()

			// Check both existing folders before replacing any draft. Keep
			// the original names to report local-only items after the pull.
			local := make(map[string][]string, len(catalogKinds))
			for _, kind := range catalogKinds {
				local[kind.dir], err = catalogLocalNames(root, kind.dir)
				if err != nil {
					return err
				}
			}
			var written []string
			for _, kind := range catalogKinds {
				if err := root.MkdirAll(kind.dir, 0o755); err != nil {
					return err
				}
				sub, err := root.OpenRoot(kind.dir)
				if err != nil {
					return err
				}
				defer sub.Close()
				for _, id := range sortedKeys(remote[kind.dir]) {
					name := id + ".json"
					data, err := json.MarshalIndent(remote[kind.dir][id], "", "  ")
					if err != nil {
						return err
					}
					if err := writePrivateFile(sub, name, append(data, '\n')); err != nil {
						return err
					}
					written = append(written, path.Join(kind.dir, name))
				}
				for _, id := range local[kind.dir] {
					if _, ok := remote[kind.dir][id]; !ok {
						a.notef("%s: not on Google Play; left as it is.", path.Join(kind.dir, id+".json"))
					}
				}
			}
			a.notef("Wrote %d files to %s.", len(written), dir)
			return a.print(mustJSON(map[string]any{"dir": dir, "files": written}), func(obj play.Object) *output.TableData {
				t := &output.TableData{Headers: []string{"FILE"}}
				for _, f := range written {
					t.Rows = append(t.Rows, []string{f})
				}
				return t
			})
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "folder to write the catalog to")
	return cmd
}

// catalogChange is one item push would send.
type catalogChange struct {
	Kind      string   `json:"kind"`
	ProductID string   `json:"productId"`
	Action    string   `json:"action"` // create, update or unchanged
	Fields    []string `json:"fields,omitempty"`

	kind catalogKind
	obj  play.Object
}

func newCatalogPushCmd(a *app) *cobra.Command {
	var (
		dir            string
		regionsVersion string
		confirm        bool
		dryRun         bool
	)
	cmd := &cobra.Command{
		Use:   "push",
		Short: "Create and update subscriptions and one-time products from files",
		Long: `Compare the folder with Google Play and send what differs: an item that
is not on Google Play is created, and an item whose file differs is
updated, writing only the top-level fields that changed. A changed list,
such as basePlans, purchaseOptions or listings, is sent whole.

Push never deletes: items on Google Play with no file are listed and
left alone.

Changes take effect at once. They are sent in batches of up to 100 items
of one kind, subscriptions first. If a batch fails, the batches before it
stay changed and the ones after it are not sent. The failed batch may
have been applied in part: run push with --dry-run again to see what is
left.

--dry-run shows what would change and sends nothing. --confirm applies
it.`,
		Example: `  playship catalog push --dir catalog --dry-run
  playship catalog push --dir catalog --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(dir) == "" {
				return usagef("--dir is required")
			}
			if confirm && dryRun {
				return usagef("--confirm and --dry-run are mutually exclusive")
			}
			if !confirm && !dryRun {
				return usagef("this changes subscriptions and products on Google Play at once: pass --dry-run to see what would change, or --confirm to apply it")
			}
			if confirm {
				if err := a.requireApply("pushing the catalog changes subscriptions and products at once"); err != nil {
					return err
				}
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			local, err := catalogLocal(dir, pkg)
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			remote, err := catalogRemote(cmd.Context(), c, pkg)
			if err != nil {
				return err
			}

			var changes []catalogChange
			for _, kind := range catalogKinds {
				for _, id := range sortedKeys(local[kind.dir]) {
					obj := local[kind.dir][id]
					change := catalogChange{Kind: kind.what, ProductID: id, kind: kind, obj: obj}
					current, exists := remote[kind.dir][id]
					switch {
					case !exists:
						change.Action = "create"
					default:
						change.Fields = changedFields(obj, current)
						change.Action = "update"
						if len(change.Fields) == 0 {
							change.Action = "unchanged"
						}
					}
					changes = append(changes, change)
				}
				for _, id := range sortedKeys(remote[kind.dir]) {
					if _, ok := local[kind.dir][id]; !ok {
						a.notef("%s %s is on Google Play but has no file; push leaves it alone.", kind.what, id)
					}
				}
			}

			pending := 0
			for _, ch := range changes {
				if ch.Action != "unchanged" {
					pending++
				}
			}
			if confirm && pending > 0 {
				version := regionsVersion
				if version == "" {
					if version, err = c.CurrentRegionsVersion(cmd.Context(), pkg); err != nil {
						return err
					}
					a.notef("Using regions version %s, the current one.", version)
				}
				done := 0
				for _, batch := range catalogBatches(changes) {
					if err := sendCatalogBatch(cmd.Context(), c, pkg, version, batch); err != nil {
						// Name enough of the batch to find it, not all hundred.
						const shown = 5
						var ids []string
						for _, ch := range batch[:min(shown, len(batch))] {
							ids = append(ids, ch.ProductID)
						}
						named := strings.Join(ids, ", ")
						if len(batch) > shown {
							named += fmt.Sprintf(" and %d more", len(batch)-shown)
						}
						return fmt.Errorf("sending %d %ss (%s): %w (%d changes before them were applied and the rest were not sent; these may have been applied in part, so run `playship catalog push --dry-run` to see what is left)",
							len(batch), batch[0].kind.what, named, err, done)
					}
					for _, ch := range batch {
						a.notef("%s %s: %s.", ch.kind.what, ch.ProductID, map[string]string{"create": "created", "update": "updated"}[ch.Action])
					}
					done += len(batch)
				}
			}
			if dryRun {
				a.notef("Dry run: %d of %d items would change. Nothing was sent.", pending, len(changes))
			}
			return a.print(mustJSON(map[string]any{"applied": confirm, "changes": changes}), func(play.Object) *output.TableData {
				t := &output.TableData{Headers: []string{"KIND", "PRODUCT ID", "ACTION", "FIELDS"}}
				for _, ch := range changes {
					t.Rows = append(t.Rows, []string{ch.Kind, ch.ProductID, ch.Action, strings.Join(ch.Fields, ", ")})
				}
				return t
			})
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "catalog folder, as written by \"playship catalog pull\"")
	cmd.Flags().StringVar(&regionsVersion, "regions-version", "", "version of Google's list of regions, e.g. 2026/01 (default: ask Google for the current one)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would change and send nothing")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "apply the changes")
	return cmd
}

// catalogRemote reads every subscription and one-time product, by kind
// and product ID.
func catalogRemote(ctx context.Context, c *play.Client, pkg string) (map[string]map[string]play.Object, error) {
	out := map[string]map[string]play.Object{}
	for _, kind := range catalogKinds {
		items, _, err := collectPages[json.RawMessage](kind.items, "pageToken", "", func(token string) (json.RawMessage, error) {
			query := url.Values{"pageSize": {"100"}}
			if token != "" {
				query.Set("pageToken", token)
			}
			raw, err := c.Do(ctx, http.MethodGet, play.AppPath(pkg, kind.list), query, nil)
			if err != nil {
				return nil, err
			}
			raw = emptyPage(raw, token)
			// Check the envelope before pagination drops it. An empty page
			// may omit its array, but an unrelated object is not an empty page.
			var page map[string]json.RawMessage
			if !utf8.Valid(raw) || json.Unmarshal(raw, &page) != nil || page == nil {
				return nil, fmt.Errorf("invalid %s response", kind.items)
			}
			if page[kind.items] == nil && len(page) != 0 && !(len(page) == 1 && page["nextPageToken"] != nil) {
				return nil, fmt.Errorf("expected %s in the API response", kind.items)
			}
			return raw, nil
		})
		if err != nil {
			return nil, err
		}
		byID := make(map[string]play.Object, len(items))
		for i, raw := range items {
			item, err := play.DecodeResource(raw)
			if _, failed := item["error"]; err != nil || failed {
				return nil, fmt.Errorf("invalid %s at position %d in API response", kind.what, i+1)
			}
			id, _ := item["productId"].(string)
			if !validCatalogID(kind.dir, id) {
				return nil, fmt.Errorf("missing or invalid productId for %s at position %d", kind.what, i+1)
			}
			if item["packageName"] != pkg {
				return nil, fmt.Errorf("%s %s: expected packageName %s in API response", kind.what, id, pkg)
			}
			if _, exists := byID[id]; exists {
				return nil, fmt.Errorf("Google Play returned more than one %s with productId %s", kind.what, id)
			}
			byID[id] = item
		}
		out[kind.dir] = byID
	}
	return out, nil
}

// catalogLocal reads the catalog folder, checking every file before
// anything is sent.
func catalogLocal(dir, pkg string) (map[string]map[string]play.Object, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, usagef("cannot open --dir: %v", err)
	}
	defer root.Close()
	out := map[string]map[string]play.Object{}
	total := 0
	for _, kind := range catalogKinds {
		out[kind.dir] = map[string]play.Object{}
		ids, err := catalogLocalNames(root, kind.dir)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			name := path.Join(kind.dir, id+".json")
			data, err := root.ReadFile(name)
			if err != nil {
				return nil, usagef("cannot read %s: %v", name, err)
			}
			if !utf8.Valid(data) {
				return nil, usagef("%s is not valid UTF-8", name)
			}
			obj, err := play.DecodeResource(data)
			if err != nil {
				return nil, usagef("%s is not a JSON object: %v", name, err)
			}
			if _, present := obj["packageName"]; present {
				in, ok := obj["packageName"].(string)
				if !ok || in == "" {
					return nil, usagef("%s has an invalid packageName", name)
				}
				if in != pkg {
					return nil, usagef("%s is for package %s, but the selected package is %s", name, in, pkg)
				}
			}
			if in, present := obj["productId"]; present && in != id {
				return nil, usagef("%s: the file name and the productId must match", name)
			}
			obj["packageName"], obj["productId"] = pkg, id
			out[kind.dir][id] = obj
			total++
		}
	}
	if total == 0 {
		return nil, usagef("%s has no subscriptions/*.json or products/*.json files; run \"playship catalog pull --dir %s\" first", dir, dir)
	}
	return out, nil
}

// catalogLocalNames lists the product IDs that have a file in one of the
// catalog's folders. A missing folder has none.
func catalogLocalNames(root *os.Root, sub string) ([]string, error) {
	f, err := root.Open(sub)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		if !validCatalogID(sub, id) {
			return nil, usagef("%s: %q is not a product ID followed by .json", sub, e.Name())
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids, nil
}

// changedFields lists the top-level fields of local that an update should
// write: those that differ from remote. Fields the file leaves out keep
// their values on Google Play.
func changedFields(local, remote play.Object) []string {
	var fields []string
	for _, name := range strings.Split(play.UpdateMask(local), ",") {
		if name == "" {
			continue
		}
		if !sameJSON(local[name], remote[name]) {
			fields = append(fields, name)
		}
	}
	return fields
}

// sameJSON compares two decoded JSON values. Numbers decoded as
// json.Number compare by their text, which is how Google Play sends them.
func sameJSON(a, b any) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(ja, jb)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func mustJSON(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}
