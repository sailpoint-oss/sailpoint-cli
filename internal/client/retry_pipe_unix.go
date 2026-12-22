// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
//go:build unix

package client

import (
	"errors"
	"syscall"
)

func retryablePipe(err error) bool {
	return errors.Is(err, syscall.EPIPE)
}
