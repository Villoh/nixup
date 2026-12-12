//go:build !linux

package ui

import "os"

func termWidth(*os.File) int { return 0 }
