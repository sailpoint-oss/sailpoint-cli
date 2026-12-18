// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package client

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"os"
)

// debugOut is where --debug output goes. It is stderr so that piping or redirecting command
// output stays clean. Tests replace it to read what was printed.
var debugOut io.Writer = os.Stderr

// redactedHeaders are replaced before anything is printed for --debug. Authorization carries the
// bearer token for the tenant, and terminal history, CI logs, and support bundles all keep it.
var redactedHeaders = []string{"Authorization", "Cookie", "Set-Cookie", "Proxy-Authorization"}

const redactedValue = "[redacted]"

// debugRequest prints the method, URL, and headers of an outgoing request when --debug is set.
// Bodies are left out on purpose, and the printed headers never include the bearer token.
func debugRequest(debug bool, req *http.Request) {
	if !debug || req == nil {
		return
	}
	clone := req.Clone(req.Context())
	scrubHeaders(clone.Header)

	dump, err := httputil.DumpRequestOut(clone, false)
	if err != nil {
		fmt.Fprintf(debugOut, "> %s %s\n", req.Method, req.URL.Redacted())
		return
	}
	fmt.Fprintf(debugOut, "> %s", dump)
}

// debugResponse prints the status and headers of a response when --debug is set. The body stays
// out of the output because a publish response carries a signed upload URL.
func debugResponse(debug bool, resp *http.Response) {
	if !debug || resp == nil {
		return
	}
	headers := resp.Header.Clone()
	scrubHeaders(headers)

	shallow := *resp
	shallow.Header = headers
	shallow.Body = http.NoBody

	dump, err := httputil.DumpResponse(&shallow, false)
	if err != nil {
		fmt.Fprintf(debugOut, "< %s\n", resp.Status)
		return
	}
	fmt.Fprintf(debugOut, "< %s", dump)
}

func scrubHeaders(h http.Header) {
	if h == nil {
		return
	}
	for _, name := range redactedHeaders {
		if h.Get(name) != "" {
			h.Set(name, redactedValue)
		}
	}
}
