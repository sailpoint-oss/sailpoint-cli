// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
)

// Config Hub's transform export omits SailPoint's built-in ("internal")
// transforms and says nothing about having done so. An explicitly requested
// built-in comes back on the export's not-found list, where it is
// indistinguishable from an id that does not exist; a "*" request reports
// nothing at all, because export-all carries no list of requested objects for
// the result to fall short of. Either way the caller is left looking at a
// transform the tenant plainly has. The explanation is assembled here, from
// the one fact the export response does not carry: which transforms are
// built-in.
//
// The omission is deliberate, not a gap to route around. A built-in carries no
// attributes to export, its id differs from tenant to tenant, and a target
// tenant will not accept a request to create one, so a package gains nothing
// by shipping it. Nothing here tries to add them; this only accounts for their
// absence.

const transformAPIType = "TRANSFORM"

const transformsEndpoint = "/v3/transforms"

// internalTransformPageLimit caps the built-ins listing. The catalogue is a
// fixed set per tenant release — seven on a current tenant — so one page
// covers it and there is no pagination loop here. A tenant that somehow
// exceeded this would have its first page explained, which still beats
// silence.
const internalTransformPageLimit = 250

// internalTransform is one built-in, reduced to the fields the notice needs.
type internalTransform struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// fetchInternalTransforms lists the tenant's built-in transforms. `internal` is
// a queryable filter property on /v3/transforms, so the server does the
// filtering rather than this reading every transform and discarding the custom
// ones.
func fetchInternalTransforms(ctx context.Context, c client.Client) ([]internalTransform, error) {
	query := url.Values{
		"filters": []string{"internal eq true"},
		"limit":   []string{fmt.Sprintf("%d", internalTransformPageLimit)},
	}

	resp, err := c.Get(ctx, transformsEndpoint+"?"+query.Encode(), marketplaceJSONHeaders())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading transforms response: %w", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("listing built-in transforms: HTTP %d", resp.StatusCode)
	}

	var transforms []internalTransform
	if err := json.Unmarshal(body, &transforms); err != nil {
		return nil, fmt.Errorf("parsing transforms response: %w", err)
	}
	return transforms, nil
}

// exportedTransformIDs adds the ids of every TRANSFORM in one export response
// to seen. Accumulated across batches rather than judged per response: one
// type's explicit ids are split over several POSTs, so a single batch's
// results do not say what the whole add returned.
func exportedTransformIDs(resp *exportResponse, seen map[string]bool) {
	if resp == nil {
		return
	}
	for _, res := range resp.Results {
		if marketplaceTypeForAPI(res.ObjectType) != transformAPIType {
			continue
		}
		for _, obj := range res.Objects {
			if id, _ := objectIdentityFields(obj.Data); id != "" {
				seen[id] = true
			}
		}
	}
}

// transformsNeedExplaining reports whether anything is missing worth chasing an
// extra API call for. An export-all can only be checked against the built-ins
// list, so it always is; an explicit request that returned as many transforms
// as it named is fully accounted for and needs nothing.
func transformsNeedExplaining(refs []string, exportedAll bool, exported map[string]bool) bool {
	if exportedAll {
		return true
	}
	return len(exported) < len(refs)
}

// skippedInternalTransforms picks the built-ins that account for what the
// export left out: for an export-all, every built-in missing from the results;
// otherwise only the ones the caller actually named, matched on id or on name
// since a ref may be either. A built-in present in the results is not
// reported — if the export ever starts shipping them, this goes quiet on its
// own rather than claiming a skip that did not happen.
func skippedInternalTransforms(internal []internalTransform, refs []string, exportedAll bool, exported map[string]bool) []internalTransform {
	requested := make(map[string]bool, len(refs))
	for _, ref := range refs {
		requested[strings.ToLower(strings.TrimSpace(ref))] = true
	}

	var skipped []internalTransform
	for _, transform := range internal {
		if transform.ID == "" || exported[transform.ID] {
			continue
		}
		if !exportedAll && !requested[strings.ToLower(transform.ID)] && !requested[strings.ToLower(transform.Name)] {
			continue
		}
		skipped = append(skipped, transform)
	}

	sort.Slice(skipped, func(i, j int) bool { return skipped[i].Name < skipped[j].Name })
	return skipped
}

// internalTransformNotice renders the skip explanation, or "" when there is
// nothing to explain. One wording serves both the named and the export-all
// case: what the caller needs either way is the name, the reason, and that it
// is expected rather than a failure to retry.
func internalTransformNotice(skipped []internalTransform) string {
	switch len(skipped) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf("Warning: %s is a built-in SailPoint transform and was not added; built-in transforms are not exportable\n",
			skipped[0].Name)
	default:
		names := make([]string, 0, len(skipped))
		for _, transform := range skipped {
			names = append(names, transform.Name)
		}
		return fmt.Sprintf("Warning: %d built-in SailPoint transforms were not added (%s); built-in transforms are not exportable\n",
			len(skipped), strings.Join(names, ", "))
	}
}

// explainSkippedTransforms writes the notice for built-ins the export omitted.
//
// A failed lookup is swallowed: the export itself has already succeeded and its
// objects are on disk by this point, so failing the add over a message the user
// did not ask for would trade a missing explanation for a broken command. The
// export's own not-found warning still prints in that case.
func explainSkippedTransforms(ctx context.Context, c client.Client, out io.Writer, refs []string, exportedAll bool, exported map[string]bool) {
	if !transformsNeedExplaining(refs, exportedAll, exported) {
		return
	}

	internal, err := fetchInternalTransforms(ctx, c)
	if err != nil {
		return
	}

	if notice := internalTransformNotice(skippedInternalTransforms(internal, refs, exportedAll, exported)); notice != "" {
		_, _ = fmt.Fprint(out, notice)
	}
}
