//go:build !windows

package ui

import "image"

func readConnProgramIcon(string) *image.RGBA { return nil }
