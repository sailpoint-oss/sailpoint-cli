// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	"errors"
	"fmt"
	"io"
)

// maxMarketplaceResponseBytes bounds memory used by marketplace API responses.
const maxMarketplaceResponseBytes = 5 << 20

// readMarketplaceResponse reads a bounded API response and applies the command context policy to read failures.
func readMarketplaceResponse(ctx context.Context, body io.Reader, description, action, retryCommand string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, maxMarketplaceResponseBytes+1))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, unreachableErrorf(action, retryCommand, ctxErr)
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, unreachableErrorf(action, retryCommand, err)
		}
		return nil, fmt.Errorf("reading %s response: %w", description, err)
	}
	if len(data) > maxMarketplaceResponseBytes {
		return nil, fmt.Errorf("%s response exceeds %d bytes", description, maxMarketplaceResponseBytes)
	}
	return data, nil
}
