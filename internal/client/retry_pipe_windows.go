// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
//go:build windows

package client

func retryablePipe(err error) bool {
	return false
}
