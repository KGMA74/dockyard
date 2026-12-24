//go:build !unix

package main

import "io/fs"

// ownedBy has no meaning on Windows, where volumes are not owned by a uid.
func ownedBy(fs.FileInfo, int) bool { return true }
