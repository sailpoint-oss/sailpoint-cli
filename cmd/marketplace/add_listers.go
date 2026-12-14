// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
)

// Listers fetch the objects a tenant has for each type that `add --interactive` offers. Each
// returns the value export accepts as listedObject.ID, so a picked object becomes a normal
// selection and goes through runAdd like a flag value.

const (
	listTransformsEndpoint  = "/transforms/v1"
	listWorkflowsEndpoint   = "/workflows/v1"
	listFormsEndpoint       = "/form-definitions/v1"
	listWidgetsEndpoint     = "/my-sailpoint/v1/widget-specifications"
	listUIPluginsEndpoint   = "/ui-plugins/v1"
	listPageSize            = 250
	maxListedObjectsPerType = 5000
)

// listedObject is one object the picker shows.
type listedObject struct {
	ID          string // the selection value: the export id for add, the asset path for remove
	Name        string
	Description string
	// asset is the package asset a remove row stands for. It is nil for tenant objects.
	asset *ManifestAsset
}

// objectLister lists every object of one type, on the tenant for add or in the package for
// remove. It passes each page to emit as soon as the page arrives, so the picker can show the
// first objects while the rest load. truncated reports that the list stopped at
// maxListedObjectsPerType. After an error, the pages already emitted stay valid.
type objectLister func(ctx context.Context, c client.Client, emit func(page []listedObject)) (truncated bool, err error)

// listerByAPIType has one lister for each entry in objectTypes.
var listerByAPIType = map[string]objectLister{
	"TRANSFORM":       listTenantTransforms,
	"WORKFLOW":        listTenantWorkflows,
	"FORM_DEFINITION": listTenantForms,
	"WIDGET":          listTenantWidgets,
	"UI_PLUGIN":       listTenantUIPlugins,
}

// getJSON sends one GET and returns the body of a 2xx response.
func getJSON(ctx context.Context, c client.Client, path string, query url.Values) ([]byte, error) {
	target := path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	resp, err := c.Get(ctx, target, marketplaceJSONHeaders())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading %s response: %w", path, err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("GET %s: %s", path, httpStatusSummary(resp.StatusCode, body))
	}
	return body, nil
}

// httpStatusSummary is "HTTP 403: <first line of the body>", kept short for one picker line.
func httpStatusSummary(status int, body []byte) string {
	msg := strings.TrimSpace(string(body))
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	if len(msg) > 200 {
		msg = msg[:200] + "..."
	}
	if msg == "" {
		return fmt.Sprintf("HTTP %d", status)
	}
	return fmt.Sprintf("HTTP %d: %s", status, msg)
}

// paginateOffset reads pages with limit and offset and emits each one. A page shorter than
// listPageSize ends the loop, and so does maxListedObjectsPerType.
func paginateOffset(ctx context.Context, c client.Client, path string, base url.Values, emit func([]listedObject),
	decode func(body []byte) (page []listedObject, rawCount int, err error)) (bool, error) {
	total := 0
	for offset := 0; ; offset += listPageSize {
		query := url.Values{}
		for k, v := range base {
			query[k] = v
		}
		query.Set("limit", strconv.Itoa(listPageSize))
		query.Set("offset", strconv.Itoa(offset))

		body, err := getJSON(ctx, c, path, query)
		if err != nil {
			return false, err
		}
		page, rawCount, err := decode(body)
		if err != nil {
			return false, fmt.Errorf("parsing %s response: %w", path, err)
		}
		truncated := total+len(page) >= maxListedObjectsPerType
		if truncated {
			page = page[:maxListedObjectsPerType-total]
		}
		total += len(page)
		emitPage(emit, page)
		if truncated {
			return true, nil
		}
		if rawCount < listPageSize {
			return false, nil
		}
	}
}

// emitPage calls emit for a page that has objects.
func emitPage(emit func([]listedObject), page []listedObject) {
	if len(page) > 0 {
		emit(page)
	}
}

type idNameDescription struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (o idNameDescription) listedObject() listedObject {
	return listedObject{ID: o.ID, Name: o.Name, Description: o.Description}
}

func decodeIDNameArray(body []byte) ([]listedObject, int, error) {
	var raw []idNameDescription
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, 0, err
	}
	objects := make([]listedObject, 0, len(raw))
	for _, o := range raw {
		if strings.TrimSpace(o.ID) == "" {
			continue
		}
		objects = append(objects, o.listedObject())
	}
	return objects, len(raw), nil
}

// listTenantTransforms lists custom transforms. Built-ins are left out because export drops
// them (see internal_transforms.go).
func listTenantTransforms(ctx context.Context, c client.Client, emit func([]listedObject)) (bool, error) {
	query := url.Values{"filters": []string{"internal eq false"}}
	return paginateOffset(ctx, c, listTransformsEndpoint, query, emit, func(body []byte) ([]listedObject, int, error) {
		var raw []struct {
			idNameDescription
			Type string `json:"type"`
		}
		if err := json.Unmarshal(body, &raw); err != nil {
			return nil, 0, err
		}
		objects := make([]listedObject, 0, len(raw))
		for _, o := range raw {
			if strings.TrimSpace(o.ID) == "" {
				continue
			}
			obj := o.listedObject()
			if obj.Description == "" {
				obj.Description = o.Type
			}
			objects = append(objects, obj)
		}
		return objects, len(raw), nil
	})
}

// listTenantWorkflows lists workflows. The endpoint has no paging and returns all of them.
func listTenantWorkflows(ctx context.Context, c client.Client, emit func([]listedObject)) (bool, error) {
	body, err := getJSON(ctx, c, listWorkflowsEndpoint, nil)
	if err != nil {
		return false, err
	}
	objects, _, err := decodeIDNameArray(body)
	if err != nil {
		return false, fmt.Errorf("parsing %s response: %w", listWorkflowsEndpoint, err)
	}
	truncated := len(objects) > maxListedObjectsPerType
	if truncated {
		objects = objects[:maxListedObjectsPerType]
	}
	emitPage(emit, objects)
	return truncated, nil
}

// listTenantForms lists form definitions. The body wraps them in "results".
func listTenantForms(ctx context.Context, c client.Client, emit func([]listedObject)) (bool, error) {
	return paginateOffset(ctx, c, listFormsEndpoint, nil, emit, func(body []byte) ([]listedObject, int, error) {
		var page struct {
			Results []idNameDescription `json:"results"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, 0, err
		}
		objects := make([]listedObject, 0, len(page.Results))
		for _, o := range page.Results {
			if strings.TrimSpace(o.ID) == "" {
				continue
			}
			objects = append(objects, o.listedObject())
		}
		return objects, len(page.Results), nil
	})
}

// listTenantUIPlugins lists UI plugin instances. Export takes the plugin instance id.
func listTenantUIPlugins(ctx context.Context, c client.Client, emit func([]listedObject)) (bool, error) {
	return paginateOffset(ctx, c, listUIPluginsEndpoint, nil, emit, func(body []byte) ([]listedObject, int, error) {
		var raw []struct {
			PluginInstanceID string            `json:"pluginInstanceId"`
			Alias            string            `json:"alias"`
			Name             map[string]string `json:"name"`
		}
		if err := json.Unmarshal(body, &raw); err != nil {
			return nil, 0, err
		}
		objects := make([]listedObject, 0, len(raw))
		for _, p := range raw {
			if strings.TrimSpace(p.PluginInstanceID) == "" {
				continue
			}
			name := localizedName(p.Name)
			if name == "" {
				name = p.Alias
			}
			objects = append(objects, listedObject{ID: p.PluginInstanceID, Name: name, Description: p.Alias})
		}
		return objects, len(raw), nil
	})
}

// localizedName returns the English name of a localized map, or any name when English is missing.
func localizedName(names map[string]string) string {
	for _, key := range []string{"en", "en-US", "en_US"} {
		if v := strings.TrimSpace(names[key]); v != "" {
			return v
		}
	}
	best := ""
	for k, v := range names {
		if v = strings.TrimSpace(v); v != "" && (best == "" || k < best) {
			best = k
		}
	}
	if best == "" {
		return ""
	}
	return strings.TrimSpace(names[best])
}

// listTenantWidgets lists tenant-scoped widget specs. Global widgets are left out because
// export refuses them. The endpoint pages with an opaque cursor in "offset", and export
// takes widgetUniqueName.
func listTenantWidgets(ctx context.Context, c client.Client, emit func([]listedObject)) (bool, error) {
	total := 0
	cursor := ""
	for {
		query := url.Values{
			"scope": []string{"tenant"},
			"limit": []string{strconv.Itoa(listPageSize)},
		}
		if cursor != "" {
			query.Set("offset", cursor)
		}
		body, err := getJSON(ctx, c, listWidgetsEndpoint, query)
		if err != nil {
			return false, err
		}
		var page struct {
			Offset  string `json:"offset"`
			Widgets []struct {
				WidgetSpec map[string]any `json:"widgetSpec"`
			} `json:"widgets"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return false, fmt.Errorf("parsing %s response: %w", listWidgetsEndpoint, err)
		}
		var objects []listedObject
		for _, w := range page.Widgets {
			uniqueName, _ := w.WidgetSpec["widgetUniqueName"].(string)
			uniqueName = strings.TrimSpace(uniqueName)
			if uniqueName == "" {
				continue
			}
			objects = append(objects, listedObject{ID: uniqueName, Name: widgetTitle(w.WidgetSpec, uniqueName), Description: uniqueName})
		}
		truncated := total+len(objects) >= maxListedObjectsPerType
		if truncated {
			objects = objects[:maxListedObjectsPerType-total]
		}
		total += len(objects)
		emitPage(emit, objects)
		if truncated {
			return true, nil
		}
		// A repeated cursor would loop forever, so it also ends the walk.
		if page.Offset == "" || page.Offset == cursor || len(page.Widgets) == 0 {
			return false, nil
		}
		cursor = page.Offset
	}
}

// widgetTitle returns a readable widget name from its spec, or fallback.
func widgetTitle(spec map[string]any, fallback string) string {
	for _, key := range []string{"title", "name", "displayName"} {
		switch v := spec[key].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case map[string]any:
			names := make(map[string]string, len(v))
			for k, raw := range v {
				if s, ok := raw.(string); ok {
					names[k] = s
				}
			}
			if s := localizedName(names); s != "" {
				return s
			}
		}
	}
	return fallback
}
