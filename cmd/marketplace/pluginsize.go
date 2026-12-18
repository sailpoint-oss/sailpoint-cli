// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import "fmt"

const (
	maxMarketplaceArtifactBytes int64 = 120 << 20
	maxMarketplaceItems               = 50
)

// Dist ceilings for a plugin tree. These match the tenant UI plugins API.
const (
	pluginDistMaxFileBytes  int64 = 10 << 20
	pluginDistMaxTotalBytes int64 = 100 << 20
	pluginDistMaxFiles            = 1000
)

func validateMarketplaceArtifactSize(size int64) error {
	if size > maxMarketplaceArtifactBytes {
		return fmt.Errorf("marketplace package artifact is %d bytes, maximum is %d bytes", size, maxMarketplaceArtifactBytes)
	}
	return nil
}

func validateMarketplaceItemCount(count int) error {
	if count > maxMarketplaceItems {
		return fmt.Errorf("marketplace package contains %d items, maximum is %d", count, maxMarketplaceItems)
	}
	return nil
}
