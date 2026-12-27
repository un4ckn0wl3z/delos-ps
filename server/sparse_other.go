//go:build !unix

package main

import "os"

func sparse(os.FileInfo) bool { return false }
